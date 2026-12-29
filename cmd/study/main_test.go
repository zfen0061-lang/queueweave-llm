package main

import (
	"bytes"
	"encoding/csv"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"

	"queueweave/internal/lab"
	"queueweave/internal/sim"
)

func policy(name string, hits, timeouts, rejected, p95 int) lab.Run {
	m := lab.Metrics{Total: 10, Completed: 10 - timeouts - rejected, TimedOut: timeouts, Rejected: rejected, SLOHits: hits}
	if m.Completed > 0 {
		m.FirstP95 = &p95
	}
	return lab.Run{Report: sim.Report{Policy: name}, Overall: m, Tenants: []lab.Tenant{{Name: "chat", Metrics: m}}}
}

func TestPairedMediansAndCounts(t *testing.T) {
	var s summary
	// Median of per-seed differences is zero for first-output p95,
	// although the candidate and baseline medians differ by 10.
	for i, base := range []int{10, 20, 100} {
		a := policy("fifo", 5, 0, 0, base)
		b := policy("rr", []int{7, 6, 2}[i], 1, 1, []int{100, 20, 30}[i])
		c := policy("drr", 0, 4, 6, 0)
		if err := s.add([]lab.Run{b, c, a}); err != nil {
			t.Fatal(err)
		}
	}
	r := s[1]
	if r.higher != 2 || r.lower != 1 || r.equal != 0 || r.arrivals != 30 || r.done != 24 || r.hits != 15 || r.rejected != 3 || r.timeouts != 3 {
		t.Fatal(r)
	}
	if median(r.sloDelta, "%+.2f") != "+10.00" || median(r.p95Delta, "%+.1f") != "+0.0" {
		t.Fatal(r)
	}
	if median(s[2].p95Delta, "%.1f") != "-" || len(s[2].tenantP95[0]) != 0 || s[2].lower != 3 {
		t.Fatal(s[2])
	}
	if median([]float64{7, 2, 1, 3}, "%.1f") != "2.5" {
		t.Fatal("even median")
	}
}

func TestInvalidPairs(t *testing.T) {
	a, b, c := policy("fifo", 1, 0, 0, 10), policy("rr", 2, 0, 0, 10), policy("drr", 3, 0, 0, 10)
	other := b
	other.Overall.Total++
	other.Overall.Completed++
	for _, runs := range [][]lab.Run{{a, b}, {a, b, b}, {a, other, c}, {a, b, policy("drr", 9, 2, 1, 40)}, {a, b, policy("unknown", 5, 0, 0, 20)}} {
		if err := new(summary).add(runs); err == nil {
			t.Fatal("accepted an invalid comparison")
		}
	}
}

func invoke(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := run(args, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func TestCSVPairedAndReproducible(t *testing.T) {
	args := []string{"-csv", "-seeds", "4", "-start", "5", "-queue", "1", "-workers", "1"}
	raw := invoke(t, args...)
	if raw != invoke(t, args...) {
		t.Fatal("CSV output is unstable")
	}
	data, err := csv.NewReader(strings.NewReader(raw)).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 1+4*4*3*4 {
		t.Fatal(len(data))
	}
	stamps := map[string]string{}
	observedRejections := false
	for _, r := range data[1:] {
		key := r[1] + "/" + r[2]
		if old := stamps[key]; len(r[3]) != 64 || (old != "" && old != r[3]) {
			t.Fatal("unpaired trace", r)
		}
		stamps[key] = r[3]
		if !slices.Contains(policies[:], r[9]) || !slices.Contains(cohorts[:], r[10]) {
			t.Fatal(r)
		}
		var counts [5]int
		for i := range counts {
			counts[i], err = strconv.Atoi(r[11+i])
			if err != nil {
				t.Fatal(err)
			}
		}
		if counts[0] != counts[1]+counts[2]+counts[3] || counts[4] > counts[1] || (r[16] == "") != (counts[1] == 0) {
			t.Fatal(r)
		}
		observedRejections = observedRejections || counts[3] > 0
	}
	if len(stamps) != 16 || !observedRejections {
		t.Fatal("missing trace or rejection")
	}
}

func TestPartialPairsAndTable(t *testing.T) {
	var s summary
	for _, timeouts := range []int{10, 0} {
		if err := s.add([]lab.Run{policy("rr", 2, 2, 0, 12), policy("drr", 1, 0, 0, 7), policy("fifo", 0, timeouts, 0, 10)}); err != nil {
			t.Fatal(err)
		}
	}
	if len(s[1].p95Delta) != 1 || len(s[1].sloDelta) != 2 {
		t.Fatal("missing baseline leaked into p95 pairs")
	}
	raw := string(table(lab.Default(), 2, [4]summary{s}))
	if !strings.Contains(raw, "10.0[1]") {
		t.Fatal(raw)
	}
	full := invoke(t)
	if !strings.Contains(full, "seeds 0..31") || !strings.Contains(full, "skew      drr") {
		t.Fatal(full)
	}
}

func TestCLIValidation(t *testing.T) {
	for _, args := range [][]string{{"-seeds", "0"}, {"-start", "-1"}, {"-start", "2147483647", "-seeds", "2"}, {"-queue", "0"}, {"-quantum", "-1"}, {"-target-ms", "0"}, {"trailing"}, {"-extra"}} {
		var out bytes.Buffer
		if err := run(args, &out, io.Discard); err == nil || out.Len() != 0 {
			t.Fatal(args, err)
		}
	}
}
