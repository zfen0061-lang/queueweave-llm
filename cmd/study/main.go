// Command study compares policies across synthetic seeds or on a public arrival trace.
package main

import (
	"bytes"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"queueweave/internal/lab"
)

var (
	scenarios = [...]string{"burst", "steady", "deadline", "skew"}
	policies  = [...]string{"fifo", "rr", "drr"}
	cohorts   = [...]string{"all", "chat", "search", "batch"}
)

type row struct {
	arrivals, done, timeouts, rejected, hits int
	higher, equal, lower                     int
	sloDelta, p95Delta                       []float64
	tenantP95                                [3][]float64
}

type summary [3]row

// add pairs outcomes by seed before any aggregation. Matching trace lengths
// make the sign of the hit count difference exact, including ties.
func (s *summary) add(runs []lab.Run) error {
	var ordered [3]lab.Run
	for _, r := range runs {
		i := slices.Index(policies[:], r.Policy)
		if i < 0 || ordered[i].Policy != "" {
			return fmt.Errorf("unexpected or duplicate policy %q", r.Policy)
		}
		ordered[i] = r
	}
	base := ordered[0].Overall
	for i, r := range ordered {
		m := r.Overall
		if m.Total <= 0 || m.Total != base.Total || m.Completed+m.TimedOut+m.Rejected != m.Total || m.SLOHits > m.Completed {
			return fmt.Errorf("invalid or unpaired %s counts", policies[i])
		}
		dest := &s[i]
		dest.arrivals += m.Total
		dest.done += m.Completed
		dest.timeouts += m.TimedOut
		dest.rejected += m.Rejected
		dest.hits += m.SLOHits
		for _, tenant := range r.Tenants {
			j := slices.Index(cohorts[1:], tenant.Name)
			if j >= 0 && tenant.FirstP95 != nil {
				dest.tenantP95[j] = append(dest.tenantP95[j], float64(*tenant.FirstP95))
			}
		}
		if i == 0 {
			continue
		}
		change := m.SLOHits - base.SLOHits
		switch {
		case change > 0:
			dest.higher++
		case change < 0:
			dest.lower++
		default:
			dest.equal++
		}
		dest.sloDelta = append(dest.sloDelta, 100*float64(change)/float64(m.Total))
		if m.FirstP95 != nil && base.FirstP95 != nil {
			dest.p95Delta = append(dest.p95Delta, float64(*m.FirstP95-*base.FirstP95))
		}
	}
	return nil
}

// Middle two values are averaged for even sample counts. Missing quantiles
// are excluded before aggregation and never replaced with zero.
func median(values []float64, format string) string {
	if len(values) == 0 {
		return "-"
	}
	s := slices.Sorted(slices.Values(values))
	return fmt.Sprintf(format, (s[(len(s)-1)/2]+s[len(s)/2])/2)
}

func table(cfg lab.Config, n int, results [4]summary) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "QueueWeave %s | seeds %d..%d | workers %d | queue %d | per-tenant %d | quantum %d | target %dms\n",
		lab.Version, cfg.Seed, cfg.Seed+n-1, cfg.Workers, cfg.Queue, cfg.PerTenant, cfg.Quantum, cfg.TargetMS)
	fmt.Fprintln(&b, "\nPaired with FIFO. Higher/same/lower count seed-level SLO rates. Deltas are paired medians.")
	fmt.Fprintln(&b, "Scenario  Policy  Higher   Same  Lower  SLO (pp)  TTFT p95 (ms)  p95 pairs")
	for j, sc := range scenarios {
		for i, p := range policies {
			if i == 0 {
				continue
			}
			r := results[j][i]
			fmt.Fprintf(&b, "%-9s %-6s %7d %6d %6d %9s %14s %10d\n",
				sc, p, r.higher, r.equal, r.lower, median(r.sloDelta, "%+.2f"), median(r.p95Delta, "%+.1f"), len(r.p95Delta))
		}
	}
	fmt.Fprintln(&b, "\nAll arrivals count toward SLO. Tenant columns show median completed-only TTFT p95 in ms.")
	fmt.Fprintln(&b, "Scenario  Policy  Arrivals   Done  Timeout  Reject   Hits       Chat     Search      Batch")
	for j, sc := range scenarios {
		for i, p := range policies {
			r := results[j][i]
			fmt.Fprintf(&b, "%-9s %-6s %8d %6d %8d %7d %6d", sc, p, r.arrivals, r.done, r.timeouts, r.rejected, r.hits)
			for _, values := range r.tenantP95 {
				label := median(values, "%.1f")
				if len(values) < n && len(values) > 0 {
					label += fmt.Sprintf("[%d]", len(values))
				}
				fmt.Fprintf(&b, " %10s", label)
			}
			fmt.Fprintln(&b)
		}
	}
	fmt.Fprintln(&b, "A dash means no observations. Brackets show the valid seed count if fewer than requested.")
	return b.Bytes()
}

// writeRows keeps denominators and trace identity beside every percentile.
func writeRows(w *csv.Writer, c lab.Comparison) error {
	str := strconv.Itoa
	cfg := c.Config
	names, seed := cohorts[:], str(cfg.Seed)
	if strings.HasPrefix(cfg.Scenario, "azure") {
		names, seed = []string{"all", "chat", "code"}, ""
	}
	for _, r := range c.Runs {
		for _, name := range names {
			var m lab.Metrics
			if name == "all" {
				m = r.Overall
			} else {
				for _, t := range r.Tenants {
					if t.Name == name {
						m = t.Metrics
						break
					}
				}
			}
			quantile := ""
			if m.FirstP95 != nil {
				quantile = str(*m.FirstP95)
			}
			if err := w.Write([]string{c.Version, cfg.Scenario, seed, c.Digest, str(cfg.Workers), str(cfg.Queue),
				str(cfg.PerTenant), str(cfg.Quantum), str(cfg.TargetMS), r.Policy, name, str(m.Total), str(m.Completed),
				str(m.TimedOut), str(m.Rejected), str(m.SLOHits), quantile}); err != nil {
				return err
			}
		}
	}
	return nil
}

func run(args []string, out, diag io.Writer) error {
	cfg := lab.Default()
	flags := flag.NewFlagSet("study", flag.ContinueOnError)
	flags.SetOutput(diag)
	n := flags.Int("seeds", 32, "number of consecutive seeds, 1..4096")
	flags.IntVar(&cfg.Seed, "start", 0, "first seed, inclusive")
	flags.IntVar(&cfg.Workers, "workers", cfg.Workers, "concurrent workers")
	flags.IntVar(&cfg.Queue, "queue", cfg.Queue, "maximum pending requests")
	flags.IntVar(&cfg.PerTenant, "per-tenant", cfg.PerTenant, "tenant waiting cap, 0 for unlimited")
	flags.IntVar(&cfg.Quantum, "quantum", cfg.Quantum, "DRR quantum")
	flags.IntVar(&cfg.TargetMS, "target-ms", cfg.TargetMS, "first-output target in ms")
	audit := flags.Bool("csv", false, "emit the underlying cohort metrics")
	azure := flags.Bool("azure", false, "compare cost estimates on public arrivals at 4/8/12/16/24 workers (or -workers)")
	decision := flags.Bool("decision", false, "select once on the first trace and check against the next window (fixed settings)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if *decision {
		if flags.NFlag() != 1 {
			return errors.New("-decision requires the frozen settings, omit other flags")
		}
		return checkDecision(out)
	}
	if *n < 1 || *n > 4096 || cfg.Seed < 0 || cfg.Seed > 2147483647-(*n-1) {
		return errors.New("expected 1..4096 seeds within [0,2147483647]")
	}
	if err := cfg.Scheduler("drr").Validate(); err != nil {
		return err
	}
	if cfg.TargetMS < 1 || cfg.TargetMS > 86400000 {
		return errors.New("target-ms must be in [1,86400000]")
	}
	sizes := []int{4, 8, 12, 16, 24}
	if *azure {
		bad := false
		flags.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "workers":
				sizes = []int{cfg.Workers}
			case "seeds", "start":
				bad = true
			}
		})
		if bad {
			return errors.New("the public trace is fixed, omit -seeds and -start")
		}
	}

	var results [4]summary
	w := csv.NewWriter(out)
	if *audit {
		if err := w.Write([]string{"version", "scenario", "seed", "trace_sha256", "workers", "queue", "per_tenant",
			"quantum", "target_ms", "policy", "cohort", "arrivals", "completed", "timed_out", "rejected", "slo_hits", "ttft_p95_ms"}); err != nil {
			return err
		}
	}
	if *azure {
		return runAzure(out, w, *audit, cfg, sizes)
	}
	for j, sc := range scenarios {
		for i := 0; i < *n; i++ {
			c := cfg
			c.Scenario = sc
			c.Seed += i
			cmp, err := lab.Compare(c)
			if err != nil {
				return fmt.Errorf("%s seed %d: %w", sc, c.Seed, err)
			}
			if err := results[j].add(cmp.Runs); err != nil {
				return err
			}
			if *audit {
				if err := writeRows(w, cmp); err != nil {
					return err
				}
			}
		}
	}
	if *audit {
		w.Flush()
		return w.Error()
	}
	_, err := out.Write(table(cfg, *n, results))
	return err
}

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
