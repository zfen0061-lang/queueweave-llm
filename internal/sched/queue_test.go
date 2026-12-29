package sched

import (
	"encoding/json"
	"errors"
	"reflect"
	"strconv"
	"testing"
)

func testConfig(policy string) Config {
	return Config{Policy: policy, Workers: 2, Queue: 64, Quantum: 4}
}

func newTestQueue(t testing.TB, c Config) *Queue {
	t.Helper()
	q, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	return q
}

func push(t testing.TB, q *Queue, jobs ...Job) {
	t.Helper()
	for _, j := range jobs {
		if err := q.Push(j); err != nil {
			t.Fatalf("push %+v: %v", j, err)
		}
	}
}

func expectIDs(t *testing.T, q *Queue, ids ...string) {
	t.Helper()
	for _, id := range ids {
		j, ok := q.Next()
		if !ok || j.ID != id {
			t.Fatalf("want next ID %q, got (%+v, %v)", id, j, ok)
		}
	}
}

func TestConfig(t *testing.T) {
	raw := []byte(`{"policy":"drr","workers":128,"queue":100000,"per_tenant":100000,"quantum":4096,"weights":{"a":1,"b":64}}`)
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	want := Config{"drr", 128, 100000, 100000, 4096, map[string]int{"a": 1, "b": 64}}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("config decode: %+v", c)
	}
	newTestQueue(t, c)
	newTestQueue(t, Config{Policy: "rr", Workers: 1, Queue: 1, Quantum: 1, PerTenant: 100000})
	for _, change := range []func(*Config){
		func(c *Config) { c.Policy = "FIFO" },
		func(c *Config) { c.Policy = "" },
		func(c *Config) { c.Workers = 0 },
		func(c *Config) { c.Workers = 129 },
		func(c *Config) { c.Queue = 0 },
		func(c *Config) { c.Queue = 100001 },
		func(c *Config) { c.PerTenant = -1 },
		func(c *Config) { c.PerTenant = 100001 },
		func(c *Config) { c.Quantum = 0 },
		func(c *Config) { c.Quantum = 4097 },
		func(c *Config) { c.Weights = map[string]int{"": 1} },
		func(c *Config) { c.Weights = map[string]int{"x": 0} },
		func(c *Config) { c.Weights = map[string]int{"y": 65} },
	} {
		invalid := testConfig("fifo")
		change(&invalid)
		if err := invalid.Validate(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("Validate(%+v)=%v", invalid, err)
		}
		if q, err := New(invalid); q != nil || !errors.Is(err, ErrInvalid) {
			t.Fatalf("New(%+v)=(%v,%v)", invalid, q, err)
		}
	}
}

func TestAdmissionAndRelease(t *testing.T) {
	for _, policy := range []string{"fifo", "rr", "drr"} {
		t.Run(policy, func(t *testing.T) {
			c := testConfig(policy)
			c.Queue = 2
			c.PerTenant = 1
			q := newTestQueue(t, c)
			a := Job{"1", "a", 1}
			b := Job{"2", "b", 4096}
			push(t, q, a)
			if err := q.Push(Job{"2", "a", 1}); !errors.Is(err, ErrTenantFull) {
				t.Fatal(err)
			}
			push(t, q, b)
			// Rejections never consume a slot, an ID or scheduling credit.
			for _, j := range []Job{{"1", "b", 0}, {"", "b", 1}, {"2", "", 1}, {"x", "x", 4097}} {
				if !errors.Is(q.Push(j), ErrInvalid) {
					t.Fatalf("accepted malformed job %+v", j)
				}
			}
			if !errors.Is(q.Push(Job{"1", "c", 10}), ErrDuplicate) {
				t.Fatal("duplicate ID lost priority")
			}
			if !errors.Is(q.Push(Job{"3", "a", 1}), ErrFull) {
				t.Fatal("global limit lost priority")
			}
			if q.Len() != 2 || q.Remove("other") || !q.Remove("1") || q.Remove("1") {
				t.Fatal("cancellation mismatch")
			}
			if got, ok := q.Next(); !ok || got != b {
				t.Fatal(got, ok)
			}
			push(t, q, a, b)
			expectIDs(t, q, "1", "2")
			if q.Len() != 0 || len(q.lanes) != 0 || q.active.Len() != 0 || q.fifo.Len() != 0 {
				t.Fatal("drained queue retained state")
			}
			if got, ok := q.Next(); ok || got != (Job{}) {
				t.Fatalf("empty queue: %+v %v", got, ok)
			}
		})
	}
}

func TestServiceOrder(t *testing.T) {
	// A has short work and two jobs fit into its first quantum. The third
	// has to wait. On the next visit its carry-over buys the fourth job.
	batch := []Job{{"a1", "a", 1}, {"a2", "a", 2}, {"a3", "a", 2}, {"a4", "a", 3}, {"b1", "b", 4}, {"b2", "b", 4}, {"b3", "b", 4}}
	for _, tc := range []struct {
		policy string
		want   []string
	}{
		{"fifo", []string{"a1", "a2", "a3", "a4", "b1", "b2", "b3"}},
		{"rr", []string{"a1", "b1", "a2", "b2", "a3", "b3", "a4"}},
		{"drr", []string{"a1", "a2", "b1", "a3", "a4", "b2", "b3"}},
	} {
		t.Run(tc.policy, func(t *testing.T) {
			q := newTestQueue(t, testConfig(tc.policy))
			push(t, q, batch...)
			expectIDs(t, q, tc.want...)
		})
	}
}

func TestWeightSnapshotAndServiceRatio(t *testing.T) {
	c := testConfig("drr")
	c.Weights = map[string]int{"a": 2}
	q := newTestQueue(t, c)
	c.Weights["b"] = 64
	c.Weights["a"] = 1
	for i := 0; i < 24; i++ {
		push(t, q, Job{"a" + strconv.Itoa(i), "a", 4}, Job{"b" + strconv.Itoa(i), "b", 4})
	}
	for i := 0; i < 10; i++ {
		expectIDs(t, q, "a"+strconv.Itoa(2*i), "a"+strconv.Itoa(2*i+1), "b"+strconv.Itoa(i))
	}
}

func TestDrrCancellationAndReactivation(t *testing.T) {
	q := newTestQueue(t, testConfig("drr"))
	push(t, q, Job{"a1", "a", 1}, Job{"a2", "a", 1}, Job{"b1", "b", 4}, Job{"b2", "b", 4})
	expectIDs(t, q, "a1")
	if !q.Remove("a2") {
		t.Fatal("pending job missing")
	}
	// The reactivated tenant joins the tail with a fresh balance.
	push(t, q, Job{"a3", "a", 4}, Job{"a4", "a", 3})
	expectIDs(t, q, "b1", "a3", "b2", "a4")
}

func TestDrrRemovingAnOpenVisitHead(t *testing.T) {
	q := newTestQueue(t, testConfig("drr"))
	push(t, q, Job{"a1", "a", 2}, Job{"a2", "a", 1}, Job{"a3", "a", 4}, Job{"b1", "b", 4})
	expectIDs(t, q, "a1")
	if !q.Remove("a2") {
		t.Fatal("pending job missing")
	}
	// Two credits remain, insufficient for the newly exposed head.
	expectIDs(t, q, "b1", "a3")
}

func TestDrrFastForwardHonorsEarliestPayableTenant(t *testing.T) {
	c := testConfig("drr")
	c.Quantum = 1
	c.Weights = map[string]int{"b": 2}
	q := newTestQueue(t, c)
	push(t, q, Job{"a", "a", 4096}, Job{"b", "b", 4096}, Job{"c", "c", 2048})
	// At round 2048 both b and c are eligible. The earlier visit wins.
	expectIDs(t, q, "b", "c", "a")
}

func TestDrrHighCostEventuallyRuns(t *testing.T) {
	c := testConfig("drr")
	c.Quantum = 1
	q := newTestQueue(t, c)
	push(t, q, Job{"large", "a", 4096}, Job{"small", "b", 1}, Job{"next", "b", 1})
	// Keep B backlogged throughout, using returned IDs again after dispatch.
	for i := 0; i < 4095; i++ {
		j, ok := q.Next()
		if !ok || j.Tenant != "b" {
			t.Fatalf("step %d got %+v", i, j)
		}
		push(t, q, j)
	}
	expectIDs(t, q, "large")
}

func TestDrrLargeBacklogAtSmallestQuantum(t *testing.T) {
	c := testConfig("drr")
	c.Queue = 100000
	if testing.Short() {
		c.Queue = 4096
	}
	c.Quantum = 1
	q := newTestQueue(t, c)
	for i := 0; i < c.Queue; i++ {
		id := strconv.Itoa(i)
		push(t, q, Job{id, id, maxCost})
	}
	for i := 0; i < c.Queue; i++ {
		got, ok := q.Next()
		if !ok || got.ID != strconv.Itoa(i) {
			t.Fatalf("at position %d got %+v", i, got)
		}
	}
}
