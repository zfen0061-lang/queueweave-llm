package sim

import (
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"strconv"
	"testing"

	"queueweave/internal/sched"
)

// tickOracle is deliberately slow. It shares only the scheduling policy:
// each millisecond it rescans every row, computing completion, expiration
// and first output from elapsed time. No calendar, heap or event replacement.
func tickOracle(t *testing.T, cfg sched.Config, trace []Request) Report {
	t.Helper()
	q, err := sched.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	report := Report{Policy: cfg.Policy, Records: make([]Record, len(trace))}
	rows := report.Records
	index := make(map[string]int)
	limit := 0
	for i, r := range trace {
		rows[i] = Record{Request: r, StartMS: -1, FirstAtMS: -1, EndMS: -1, Worker: -1}
		index[r.ID] = i
		limit += r.AtMS + r.ServiceMS
	}
	occupied := make([]bool, cfg.Workers)
	dispatch := func(now int) {
		for w, busy := range occupied {
			if busy {
				continue
			}
			job, ok := q.Next()
			if !ok {
				break
			}
			row := &rows[index[job.ID]]
			row.StartMS, row.Worker = now, w
			occupied[w] = true
		}
	}
	for now := 0; now <= limit; now++ {
		for i := range rows {
			r := &rows[i]
			if r.Status != "" || r.AtMS >= now {
				continue
			}
			switch {
			case r.StartMS >= 0 && now-r.StartMS == r.ServiceMS:
				r.Status = "done"
			case r.DeadlineMS > 0 && now-r.AtMS == r.DeadlineMS:
				r.Status = "timeout"
			}
			if r.Status != "timeout" && r.StartMS >= 0 && now-r.StartMS == r.FirstMS {
				r.FirstAtMS = now
			}
			if r.Status != "" {
				r.EndMS = now
				if r.Worker >= 0 {
					occupied[r.Worker] = false
				} else if !q.Remove(r.ID) {
					t.Fatalf("oracle lost %q", r.ID)
				}
			}
		}
		dispatch(now)
		for i := range rows {
			r := &rows[i]
			if r.AtMS != now {
				continue
			}
			err := q.Push(sched.Job{ID: r.ID, Tenant: r.Tenant, Cost: r.Cost})
			switch {
			case err == nil:
				dispatch(now)
			case errors.Is(err, sched.ErrFull):
				r.Status, r.EndMS = "rejected", now
			case errors.Is(err, sched.ErrTenantFull):
				r.Status, r.EndMS = "tenant_full", now
			default:
				t.Fatal(err)
			}
			report.MaxWaiting = max(report.MaxWaiting, q.Len())
		}
	}
	return report
}

func checkClock(t *testing.T, cfg sched.Config, trace []Request) {
	t.Helper()
	got, want := mustRun(t, cfg, trace), tickOracle(t, cfg, trace)
	if got.MaxWaiting != want.MaxWaiting || !slices.Equal(got.Records, want.Records) {
		t.Fatalf("clock disagreement for %+v\ntrace %+v\ngot %+v\nwant %+v", cfg, trace, got, want)
	}
}

func TestExhaustiveSmallTraces(t *testing.T) {
	// Every ordered triple from seven timing and tenant patterns, including
	// repeated patterns with distinct IDs. 343 x 3 policies x 2 worker counts.
	cases := []Request{
		{Tenant: "x", AtMS: 0, ServiceMS: 1, FirstMS: 1, Cost: 1},
		{Tenant: "x", AtMS: 0, ServiceMS: 5, FirstMS: 3, Cost: 5, DeadlineMS: 3},
		{Tenant: "y", AtMS: 0, ServiceMS: 2, FirstMS: 1, Cost: 1, DeadlineMS: 2},
		{Tenant: "y", AtMS: 1, ServiceMS: 7, FirstMS: 2, Cost: 2, DeadlineMS: 3},
		{Tenant: "x", AtMS: 2, ServiceMS: 4, FirstMS: 1, Cost: 1, DeadlineMS: 1},
		{Tenant: "z", AtMS: 3, ServiceMS: 1, FirstMS: 1, Cost: 1, DeadlineMS: 1},
		{Tenant: "x", AtMS: 1, ServiceMS: 2, FirstMS: 1, Cost: 3},
	}
	for _, a := range cases {
		for _, b := range cases {
			for _, c := range cases {
				input := []Request{a, b, c}
				for i := range input {
					input[i].ID = strconv.Itoa(i)
				}
				for _, p := range []string{"fifo", "rr", "drr"} {
					for _, w := range []int{1, 2} {
						checkClock(t, config(p, w, 2), input)
					}
				}
			}
		}
	}
}

// A small byte representation keeps fuzz cases cheap to shrink and bound.
func checkBytes(t *testing.T, raw []byte) {
	t.Helper()
	if len(raw) < 6 {
		return
	}
	cfg := config([]string{"fifo", "rr", "drr"}[raw[0]%3], int(raw[1]%4)+1, int(raw[2]%9)+1)
	cfg.Quantum = 1 + int(raw[3]%9)
	cfg.PerTenant = int(raw[4] % 5)
	cfg.Weights = map[string]int{"1": 1 + int(raw[5]%8)}
	trace := make([]Request, 0, 20)
	for pos := 6; pos+5 < len(raw) && len(trace) < cap(trace); pos += 6 {
		d := raw[pos : pos+6]
		service := 1 + int(d[1]%12)
		trace = append(trace, Request{
			ID: strconv.Itoa(pos), Tenant: strconv.Itoa(int(d[0] % 5)), ServiceMS: service,
			FirstMS: 1 + int(d[2])%service, Cost: 1 + int(d[3]), AtMS: int(d[4] % 9), DeadlineMS: int(d[5] % 24),
		})
	}
	if len(trace) > 0 {
		checkClock(t, cfg, trace)
	}
}

func TestMixedTraces(t *testing.T) {
	rng := rand.New(rand.NewSource(73))
	raw := make([]byte, 126)
	for i := 0; i < 500; i++ {
		_, _ = rng.Read(raw)
		checkBytes(t, raw)
	}
}

func FuzzClock(f *testing.F) {
	f.Add([]byte("A queue survives cancellation and late arrivals."))
	f.Add([]byte{2, 0, 5, 2, 4, 8, 0, 7, 2, 5, 0, 8, 1, 3, 1, 4, 0, 5, 1, 4, 2, 1, 0, 7})
	f.Fuzz(checkBytes)
}

func BenchmarkReplay(b *testing.B) {
	trace := make([]Request, 10000)
	for i := range trace {
		trace[i] = Request{
			ID: strconv.Itoa(i), Tenant: strconv.Itoa(i % 8), AtMS: i / 4, Cost: i%31 + 1,
			ServiceMS: i%17 + 1, FirstMS: 1, DeadlineMS: 300,
		}
	}
	for _, p := range []string{"fifo", "rr", "drr"} {
		b.Run(fmt.Sprintf("%s-10k", p), func(b *testing.B) {
			cfg := config(p, 16, 500)
			cfg.Quantum = 8
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := Run(cfg, trace); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
