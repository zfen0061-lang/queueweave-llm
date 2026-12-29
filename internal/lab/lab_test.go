package lab

import (
	"bytes"
	"encoding/json"
	"fmt"
	"queueweave/internal/sim"
	"slices"
	"strings"
	"testing"
)

func TestPresets(t *testing.T) {
	for _, scene := range []string{"burst", "steady", "deadline", "skew"} {
		t.Run(scene, func(t *testing.T) {
			c := Default()
			c.Scenario = scene
			r, err := Compare(c)
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Runs) != 3 || len(r.Trace) == 0 || len(r.Digest) != 64 {
				t.Fatal("missing output")
			}
			for _, run := range r.Runs {
				m := run.Overall
				t.Logf("%s %s n=%d completed=%d timeouts=%d SLO=%d TTFT95=%d peak=%d makespan=%d", scene, run.Policy, m.Total, m.Completed, m.TimedOut, m.SLOHits, *m.FirstP95, run.MaxWaiting, run.DurationMS)
				if m.Total != len(r.Trace) || m.Total != m.Completed+m.Rejected+m.TimedOut || m.SLOHits > m.Completed || m.BusyMS > int64(run.DurationMS)*int64(c.Workers) {
					t.Fatal(m)
				}
				totals := [5]int{}
				for _, g := range run.Tenants {
					totals[0] += g.Total
					totals[1] += g.Completed
					totals[2] += g.SLOHits
					totals[3] += g.Rejected
					totals[4] += g.TimedOut
					if g.FirstP95 != nil {
						t.Logf("  %s TTFT95=%d SLO=%d/%d", g.Name, *g.FirstP95, g.SLOHits, g.Total)
					}
				}
				if totals != ([5]int{m.Total, m.Completed, m.SLOHits, m.Rejected, m.TimedOut}) {
					t.Fatal("tenant accounting")
				}
			}
			wire, _ := json.Marshal(r.Frozen())
			frozen, e := Parse(wire)
			if e != nil {
				t.Fatal(e)
			}
			again, e := Compare(frozen)
			if e != nil {
				t.Fatal(e)
			}
			a, _ := json.Marshal(r.Runs)
			b, _ := json.Marshal(again.Runs)
			if r.Digest != again.Digest || !bytes.Equal(a, b) {
				t.Fatalf("replay did not reproduce: %s", r.Digest)
			}
			d := c
			d.Seed++
			other, _ := Compare(d)
			if other.Digest == r.Digest {
				t.Fatal("different seed gave same trace")
			}
			d = c
			d.Workers = 2
			d.TargetMS = 1500
			other, _ = Compare(d)
			if other.Digest != r.Digest {
				t.Fatal("knobs changed trace")
			}
		})
	}
}
func TestLatencyAndDenominator(t *testing.T) {
	c := Default()
	c.Scenario = "custom"
	c.Workers = 1
	c.Queue = 1
	c.TargetMS = 3
	c.Trace = []sim.Request{
		{ID: "a", Tenant: "a", AtMS: 0, Cost: 10, ServiceMS: 5, FirstMS: 3},
		{ID: "b", Tenant: "b", AtMS: 0, Cost: 10, ServiceMS: 5, FirstMS: 1, DeadlineMS: 4},
		{ID: "c", Tenant: "c", AtMS: 2, Cost: 1, ServiceMS: 1, FirstMS: 1},
		{ID: "d", Tenant: "b", AtMS: 5, Cost: 1, ServiceMS: 10, FirstMS: 1, DeadlineMS: 3},
	}
	cmp, e := Compare(c)
	if e != nil {
		t.Fatal(e)
	}
	for _, r := range cmp.Runs {
		t1 := r.Overall
		if t1.Total != 4 || t1.TimedOut != 2 || t1.Rejected != 1 || t1.Completed != 1 || t1.SLOHits != 1 || *t1.FirstP95 != 3 || t1.BusyMS != 8 || *t1.WaitP95 != 0 {
			t.Errorf("%s %#v", r.Policy, t1)
		}
		if r.Tenants[1].FirstP95 != nil || r.Tenants[2].WaitP95 != nil {
			t.Error("null quantile was not preserved")
		}
	}
}
func TestQuantile(t *testing.T) {
	vals := make([]int, 20)
	for i := range vals {
		vals[i] = i + 1
	}
	if *q(vals, 95) != 19 || *q(vals[:19], 95) != 19 || *q(vals, 50) != 10 || q(nil, 50) != nil {
		t.Fatal("nearest rank")
	}
}
func TestRejectInvalid(t *testing.T) {
	for _, raw := range []string{``, `null`, `[]`, `{"workers":0}`, `{"scenario":"abc"}`, `{"xx":42}`, `{} []`, `{"seed":-3}`, `{"scenario":"custom"}`, `{"scenario":"steady","trace":[]}`, `{"target_ms":0}`, `{"weights":{" ":2}}`, `{"weights":{"A":0}}`, `{"seed":2.5}`, `[{}]`, string([]byte{0xff}), strings.Repeat("x", MaxBytes+1)} {
		if _, e := ReplayJSON([]byte(raw)); e == nil {
			t.Errorf("accepted %.45s", raw)
		}
	}
	c := Default()
	c.Scenario = "custom"
	for i := 0; i < 65; i++ {
		id := fmt.Sprint(i)
		c.Trace = append(c.Trace, sim.Request{ID: id, Tenant: id, Cost: 1, ServiceMS: 1, FirstMS: 1})
	}
	if _, e := Compare(c); e == nil {
		t.Fatal("too many tenants")
	}
}
func TestDirectTrace(t *testing.T) {
	raw := `[{"id":"🔖","tenant":"甲","cost":1,"service_ms":17,"first_ms":2,"at_ms":4,"deadline_ms":0}]`
	for _, s := range []string{raw, `{"trace":` + raw + `}`} {
		wire, e := ReplayJSON([]byte(s))
		if e != nil {
			t.Fatal(e)
		}
		var got Comparison
		if e = json.Unmarshal(wire, &got); e != nil {
			t.Fatal(e)
		}
		if got.Runs[2].DurationMS != 21 || got.Trace[0].Tenant != "甲" || got.Config.Scenario != "custom" {
			t.Fatal(got)
		}
	}
}

func TestExplicitNullAndPadding(t *testing.T) {
	for _, src := range []string{`{"trace":null}`, `{"seed":null}`, `{"workers":null}`, `{"scenario":null}`, `{}` + strings.Repeat(" ", MaxBytes)} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Error("ambiguous input accepted")
		}
	}
}
func TestBusyTimeBeyondInt32(t *testing.T) {
	c := Default()
	c.Workers = 32
	c.Scenario = "custom"
	for i := range 32 {
		c.Trace = append(c.Trace, sim.Request{ID: fmt.Sprint(i), Tenant: "large", Cost: 1, FirstMS: 1, ServiceMS: 86400000})
	}
	r, err := Compare(c)
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range r.Runs {
		if run.Overall.BusyMS != 32*86400000 {
			t.Fatal("overflow", run.Overall.BusyMS)
		}
	}
}
func TestJSONIsStable(t *testing.T) {
	src := []byte(`{"scenario":"skew","weights":{"search":4,"chat":2,"batch":1}}`)
	a, e := ReplayJSON(src)
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 5; i++ {
		b, e := ReplayJSON(src)
		if e != nil || !slices.Equal(a, b) {
			t.Fatal("not reproducible")
		}
	}
}
func BenchmarkReplay(b *testing.B) {
	c := Default()
	c.Scenario = "deadline"
	for i := 0; i < b.N; i++ {
		if _, e := Compare(c); e != nil {
			b.Fatal(e)
		}
	}
}
