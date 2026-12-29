// Package lab is the experiment boundary shared by the CLI, HTTP and WebAssembly.
package lab

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"queueweave/internal/sched"
	"queueweave/internal/sim"
)

const (
	Version    = "1.1.0"
	MaxBytes   = 6 << 20
	MaxTenants = 64
)

// Config is the portable, replayable input to a three-policy comparison.
// Trace is set only for a custom workload. A preset is frozen on export.
type Config struct {
	Scenario  string         `json:"scenario"`
	Seed      int            `json:"seed"`
	Workers   int            `json:"workers"`
	Queue     int            `json:"queue"`
	PerTenant int            `json:"per_tenant"`
	Quantum   int            `json:"quantum"`
	Weights   map[string]int `json:"weights,omitempty"`
	TargetMS  int            `json:"target_ms"`
	Trace     []sim.Request  `json:"trace,omitempty"`
}

func Default() Config {
	return Config{Scenario: "burst", Seed: 17, Workers: 4, Queue: 96, Quantum: 8, TargetMS: 500}
}

func (c Config) Scheduler(policy string) sched.Config {
	return sched.Config{Policy: policy, Workers: c.Workers, Queue: c.Queue, PerTenant: c.PerTenant, Quantum: c.Quantum, Weights: c.Weights}
}

// Metrics counts every arrival. Latency quantiles only describe completed calls.
// Null rather than zero makes a cohort with no completions unambiguous.
type Metrics struct {
	Total     int   `json:"total"`
	Completed int   `json:"completed"`
	TimedOut  int   `json:"timed_out"`
	Rejected  int   `json:"rejected"`
	SLOHits   int   `json:"slo_hits"`
	FirstP50  *int  `json:"first_p50_ms"`
	FirstP95  *int  `json:"first_p95_ms"`
	WaitP95   *int  `json:"wait_p95_ms"`
	EndP95    *int  `json:"end_p95_ms"`
	BusyMS    int64 `json:"busy_ms"`
}

type Tenant struct {
	Name string `json:"name"`
	Metrics
}
type Run struct {
	sim.Report
	DurationMS int      `json:"duration_ms"`
	Overall    Metrics  `json:"overall"`
	Tenants    []Tenant `json:"tenants"`
}
type Comparison struct {
	Version string        `json:"version"`
	Digest  string        `json:"trace_sha256"`
	Config  Config        `json:"config"`
	Trace   []sim.Request `json:"trace"`
	Runs    []Run         `json:"runs"`
}

// Parse accepts one configuration object or a bare request array.
func Parse(data []byte) (Config, error) {
	c := Default()
	if len(data) > MaxBytes {
		return c, errors.New("input exceeds 6 MiB")
	}
	if !utf8.Valid(data) {
		return c, errors.New("input must use UTF-8")
	}
	raw := bytes.TrimSpace(data)
	if len(raw) == 0 {
		return c, errors.New("empty input")
	}
	var dest any = &c
	if raw[0] == '[' {
		dest = &c.Trace
	} else if raw[0] != '{' {
		return c, errors.New("expected a JSON configuration or a trace array")
	}
	shape, err := checkFields(raw)
	if err != nil {
		return c, err
	}
	if shape.rows > 0 {
		c.Trace = make([]sim.Request, 0, shape.rows)
	}
	if err := json.Unmarshal(raw, dest); err != nil {
		return c, fmt.Errorf("invalid JSON: %w", err)
	}
	if c.Trace != nil && !shape.hasScenario {
		c.Scenario = "custom"
	}
	return c, nil
}

func validLabel(s string, limit int) bool {
	return s != "" && utf8.ValidString(s) && len(s) <= limit && strings.TrimSpace(s) == s &&
		strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) == -1
}
func traceFor(c Config) ([]sim.Request, error) {
	if err := c.Scheduler("drr").Validate(); err != nil {
		return nil, err
	}
	if c.TargetMS < 1 || c.TargetMS > 86400000 {
		return nil, errors.New("target_ms must be in [1,86400000]")
	}
	if c.Seed < 0 || c.Seed > 2147483647 {
		return nil, errors.New("seed must be in [0,2147483647]")
	}
	if len(c.Weights) > MaxTenants {
		return nil, errors.New("at most 64 weight overrides")
	}
	for name := range c.Weights {
		if !validLabel(name, 64) {
			return nil, errors.New("invalid weight tenant")
		}
	}
	if c.Scenario != "custom" {
		if c.Trace != nil {
			return nil, errors.New("a trace requires the custom scenario")
		}
		return Generate(c.Scenario, c.Seed)
	}
	if len(c.Trace) < 1 || len(c.Trace) > 20000 {
		return nil, errors.New("trace requires 1 to 20000 requests")
	}
	names := map[string]bool{}
	for i, r := range c.Trace {
		if !validLabel(r.ID, 96) || !validLabel(r.Tenant, 64) {
			return nil, fmt.Errorf("row %d: invalid ID or tenant (1..96 / 1..64 bytes, no controls or outer spaces)", i+1)
		}
		names[r.Tenant] = true
		if len(names) > MaxTenants {
			return nil, errors.New("at most 64 distinct tenants")
		}
	}
	return c.Trace, nil
}

func Compare(c Config) (Comparison, error) {
	rows, err := traceFor(c)
	if err != nil {
		return Comparison{}, err
	}
	wire, err := json.Marshal(rows)
	if err != nil {
		return Comparison{}, err
	}
	c.Trace = nil
	out := Comparison{Version: Version, Config: c, Digest: fmt.Sprintf("%x", sha256.Sum256(wire)), Trace: rows}
	for _, p := range []string{"fifo", "rr", "drr"} {
		report, err := sim.Run(c.Scheduler(p), rows)
		if err != nil {
			return Comparison{}, err
		}
		out.Runs = append(out.Runs, summarize(report, c.TargetMS))
	}
	return out, nil
}

// ReplayJSON is intentionally also used by the WASM bridge. No separate JS simulator.
func ReplayJSON(data []byte) ([]byte, error) {
	return compareJSON(Parse(data))
}

// ReplayCSV uses the same engine and response shape as a JSON replay.
func ReplayCSV(data []byte) ([]byte, error) {
	return compareJSON(ParseCSV(data))
}

func compareJSON(c Config, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	out, err := Compare(c)
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// Frozen returns a self-contained, preset-independent input.
func (c Comparison) Frozen() Config {
	cfg := c.Config
	cfg.Scenario = "custom"
	cfg.Trace = c.Trace
	return cfg
}

type totals struct {
	Metrics
	first, wait, end []int
}

func (t *totals) add(r sim.Record, target int) {
	t.Total++
	if r.StartMS >= 0 {
		t.BusyMS += int64(r.EndMS - r.StartMS)
	}
	switch r.Status {
	case "done":
		t.Completed++
		first := r.FirstAtMS - r.AtMS
		if first <= target {
			t.SLOHits++
		}
		t.first = append(t.first, first)
		t.wait = append(t.wait, r.StartMS-r.AtMS)
		t.end = append(t.end, r.EndMS-r.AtMS)
	case "timeout":
		t.TimedOut++
	case "tenant_full", "rejected":
		t.Rejected++
	}
}

// q assumes sorted ascending and uses the nearest-rank definition.
func q(s []int, p int) *int {
	if len(s) == 0 {
		return nil
	}
	x := s[(len(s)*p+99)/100-1]
	return &x
}
func (t *totals) metrics() Metrics {
	slices.Sort(t.first)
	slices.Sort(t.wait)
	slices.Sort(t.end)
	t.FirstP50 = q(t.first, 50)
	t.FirstP95 = q(t.first, 95)
	t.WaitP95 = q(t.wait, 95)
	t.EndP95 = q(t.end, 95)
	return t.Metrics
}
func summarize(report sim.Report, target int) Run {
	var a totals
	g := map[string]*totals{}
	names := []string{}
	maxTime := 0
	for _, r := range report.Records {
		a.add(r, target)
		if g[r.Tenant] == nil {
			g[r.Tenant] = &totals{}
			names = append(names, r.Tenant)
		}
		g[r.Tenant].add(r, target)
		maxTime = max(maxTime, r.EndMS)
	}
	slices.Sort(names)
	r := Run{Report: report, DurationMS: maxTime, Overall: a.metrics()}
	for _, n := range names {
		r.Tenants = append(r.Tenants, Tenant{Name: n, Metrics: g[n].metrics()})
	}
	return r
}
