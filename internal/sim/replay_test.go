package sim

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"queueweave/internal/sched"
)

func config(policy string, workers, size int) sched.Config {
	return sched.Config{Policy: policy, Workers: workers, Queue: size, Quantum: 1}
}

func mustRun(t testing.TB, cfg sched.Config, input []Request) Report {
	t.Helper()
	got, err := Run(cfg, input)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Records) != len(input) || got.Policy != cfg.Policy {
		t.Fatalf("bad report: %+v", got)
	}
	return got
}

func check(t *testing.T, got Record, status string, worker, start, first, end int) {
	t.Helper()
	want := Record{Request: got.Request, Status: status, Worker: worker, StartMS: start, FirstAtMS: first, EndMS: end}
	if got != want {
		t.Fatalf("record %s\ngot  %+v\nwant %+v", got.ID, got, want)
	}
}

func TestSimultaneousEvents(t *testing.T) {
	// Requests are deliberately unsorted. Two workers finish together at 5.
	trace := []Request{
		{ID: "new", Tenant: "a", AtMS: 5, Cost: 1, ServiceMS: 2, FirstMS: 1},
		{ID: "first", Tenant: "a", AtMS: 0, Cost: 1, ServiceMS: 5, FirstMS: 1, DeadlineMS: 5},
		{ID: "second", Tenant: "a", AtMS: 0, Cost: 1, ServiceMS: 5, FirstMS: 5},
		{ID: "expires", Tenant: "b", AtMS: 1, Cost: 1, ServiceMS: 1, FirstMS: 1, DeadlineMS: 4},
		{ID: "older", Tenant: "b", AtMS: 1, Cost: 1, ServiceMS: 6, FirstMS: 3},
		{ID: "last", Tenant: "c", AtMS: 5, Cost: 1, ServiceMS: 1, FirstMS: 1},
	}
	for _, policy := range []string{"fifo", "rr", "drr"} {
		t.Run(policy, func(t *testing.T) {
			before := slices.Clone(trace)
			got := mustRun(t, config(policy, 2, 2), trace)
			if got.MaxWaiting != 2 || !slices.Equal(before, trace) {
				t.Fatalf("mutated input or peak mismatch: %+v", got)
			}
			for i, r := range got.Records {
				if r.Request != trace[i] {
					t.Fatal("report order changed")
				}
			}
			r := got.Records
			check(t, r[0], "done", 1, 5, 6, 7)
			check(t, r[1], "done", 0, 0, 1, 5)
			check(t, r[2], "done", 1, 0, 5, 5)
			check(t, r[3], "timeout", -1, -1, -1, 5)
			check(t, r[4], "done", 0, 5, 8, 11)
			check(t, r[5], "done", 1, 7, 8, 8)
			if !reflect.DeepEqual(got, mustRun(t, config(policy, 2, 2), trace)) {
				t.Fatal("nondeterministic report")
			}
		})
	}
}

func TestRunningTimeoutAndNoStaleWorkerRelease(t *testing.T) {
	trace := []Request{
		{ID: "a", Tenant: "x", Cost: 1, ServiceMS: 5, FirstMS: 4, DeadlineMS: 3},
		{ID: "b", Tenant: "x", Cost: 1, ServiceMS: 4, FirstMS: 1, DeadlineMS: 4},
		{ID: "c", Tenant: "x", Cost: 1, ServiceMS: 9, FirstMS: 1, DeadlineMS: 7},
		{ID: "d", Tenant: "x", Cost: 1, ServiceMS: 4, FirstMS: 4, DeadlineMS: 11},
		{ID: "e", Tenant: "x", Cost: 1, ServiceMS: 6, FirstMS: 2},
	}
	r := mustRun(t, config("fifo", 1, 4), trace).Records
	check(t, r[0], "timeout", 0, 0, -1, 3)
	check(t, r[1], "timeout", 0, 3, -1, 4) // unfinished at the first-token boundary
	check(t, r[2], "timeout", 0, 4, 5, 7)
	check(t, r[3], "done", 0, 7, 11, 11) // completion at the deadline wins
	check(t, r[4], "done", 0, 11, 13, 17)
}

func TestAdmissionWaitingOnly(t *testing.T) {
	cfg := config("fifo", 2, 2)
	cfg.PerTenant = 1
	trace := make([]Request, 7)
	for i := range trace {
		trace[i] = Request{ID: strconv.Itoa(i), Tenant: "a", Cost: 1, ServiceMS: 9, FirstMS: 1}
	}
	trace[2].DeadlineMS = 2
	trace[4].Tenant = "b"
	trace[6].AtMS = 2
	report := mustRun(t, cfg, trace)
	if report.MaxWaiting != 2 {
		t.Errorf("peak waiting = %d", report.MaxWaiting)
	}
	r := report.Records
	check(t, r[0], "done", 0, 0, 1, 9)
	check(t, r[1], "done", 1, 0, 1, 9)
	check(t, r[2], "timeout", -1, -1, -1, 2)
	check(t, r[3], "tenant_full", -1, -1, -1, 0)
	check(t, r[4], "done", 0, 9, 10, 18)
	check(t, r[5], "rejected", -1, -1, -1, 0) // full queue precedes per-tenant limit
	check(t, r[6], "done", 1, 9, 10, 18)      // expired pending job freed capacity
	empty := mustRun(t, cfg, trace[:2])
	if empty.MaxWaiting != 0 {
		t.Fatal("immediate dispatch should not count as waiting")
	}
}

func TestPoliciesActuallyDisagree(t *testing.T) {
	trace := []Request{
		{ID: "start", Tenant: "warmup", Cost: 1, ServiceMS: 1, FirstMS: 1},
		{ID: "a", Tenant: "heavy", Cost: 3, ServiceMS: 1, FirstMS: 1},
		{ID: "b", Tenant: "heavy", Cost: 3, ServiceMS: 1, FirstMS: 1},
		{ID: "c", Tenant: "light", Cost: 1, ServiceMS: 1, FirstMS: 1},
		{ID: "d", Tenant: "light", Cost: 1, ServiceMS: 1, FirstMS: 1},
	}
	for _, tc := range []struct {
		policy string
		weight int
		want   string
	}{
		{"fifo", 1, "abcd"}, {"rr", 1, "acbd"}, {"drr", 1, "cdab"}, {"drr", 3, "acbd"},
	} {
		cfg := config(tc.policy, 1, 5)
		cfg.Weights = map[string]int{"heavy": tc.weight}
		got := mustRun(t, cfg, trace)
		order := make([]string, 5)
		for _, r := range got.Records {
			order[r.StartMS] = r.ID
		}
		if actual := strings.Join(order[1:], ""); actual != tc.want {
			t.Errorf("%s weight=%d order %s want %s", tc.policy, tc.weight, actual, tc.want)
		}
	}
}

func TestValidationIsAtomic(t *testing.T) {
	cfg := config("fifo", 1, 2)
	good := Request{ID: "ok", Tenant: "ok", Cost: 1, ServiceMS: 5, FirstMS: 1}
	bad := func(t *testing.T, input []Request) {
		t.Helper()
		got, err := Run(cfg, input)
		if err == nil || !reflect.DeepEqual(got, Report{}) {
			t.Fatalf("partial result or missing error: %v / %v", got, err)
		}
	}
	bad(t, nil)
	bad(t, make([]Request, maxRequests+1))
	bad(t, []Request{good, good})
	for _, m := range []func(*Request){
		func(r *Request) { r.ID = "" },
		func(r *Request) { r.Tenant = " \n\t" },
		func(r *Request) { r.ID = "\xff" },
		func(r *Request) { r.Tenant = "\xfe" },
		func(r *Request) { r.AtMS = -1 },
		func(r *Request) { r.AtMS = maxMS + 1 },
		func(r *Request) { r.FirstMS = 0 },
		func(r *Request) { r.FirstMS = r.ServiceMS + 1 },
		func(r *Request) { r.ServiceMS = 0 },
		func(r *Request) { r.ServiceMS = maxMS + 1 },
		func(r *Request) { r.Cost = 0 },
		func(r *Request) { r.Cost = 4097 },
		func(r *Request) { r.DeadlineMS = -1 },
		func(r *Request) { r.DeadlineMS = maxMS + 1 },
	} {
		r := good
		r.ID = "other"
		m(&r)
		bad(t, []Request{good, r})
	}
	cfg.Workers = 0
	if _, err := Run(cfg, []Request{good}); !errors.Is(err, sched.ErrInvalid) {
		t.Fatalf("config: %v", err)
	}
}

func TestSparseMaximumTrace(t *testing.T) {
	trace := make([]Request, maxRequests)
	for i := range trace {
		trace[i] = Request{ID: fmt.Sprint(i), Tenant: "t", AtMS: maxMS, Cost: 4096, FirstMS: maxMS, ServiceMS: maxMS}
	}
	trace[0].DeadlineMS = maxMS
	got, err := Run(config("fifo", 1, maxRequests), trace)
	if strconv.IntSize == 32 {
		if err == nil || !strings.Contains(err.Error(), "overflows") {
			t.Fatalf("missing overflow protection: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	last := got.Records[len(trace)-1]
	if int64(last.EndMS) != int64(maxRequests+1)*maxMS || got.MaxWaiting != maxRequests-1 || last.FirstAtMS != last.EndMS {
		t.Errorf("last=%+v peak=%d", last, got.MaxWaiting)
	}
}

func TestRecordFlatJSON(t *testing.T) {
	r := mustRun(t, config("fifo", 1, 2), []Request{{ID: "x", Tenant: "t", AtMS: 5, Cost: 2, ServiceMS: 3, FirstMS: 1, DeadlineMS: 0}})
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	record := decoded["records"].([]any)[0].(map[string]any)
	for _, key := range strings.Fields("id tenant at_ms cost service_ms first_ms deadline_ms start_ms first_at_ms end_ms status worker") {
		if _, ok := record[key]; !ok {
			t.Fatalf("missing %s: %s", key, data)
		}
	}
	if _, ok := decoded["max_waiting"]; !ok {
		t.Fatal("missing max_waiting")
	}
}
