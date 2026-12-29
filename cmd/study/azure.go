package main

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"

	"queueweave/internal/lab"
)

// The public trace is a single holdout window. Capacity is varied independently
// of the estimates. Hindsight is shown as a diagnostic, never an online policy.
func runAzure(out io.Writer, w *csv.Writer, audit bool, cfg lab.Config, sizes []int) error {
	var report bytes.Buffer
	fmt.Fprintf(&report, "QueueWeave %s | Microsoft Azure 2023 arrivals | simulated service | one 8-minute window\n", lab.Version)
	fmt.Fprintf(&report, "queue %d | tenant cap %d | quantum %d | target %dms | p95 on completed only\n", cfg.Queue, cfg.PerTenant, cfg.Quantum, cfg.TargetMS)
	fmt.Fprintln(&report, "Azure = tenant median. Pooled = shared median. Oracle = hindsight only. See docs/azure.md.")
	fmt.Fprintln(&report, "Workers   Estimate       Policy   Done  Reject   Hits   Rate     P95 ms    Chat hits   Code hits")
	for _, size := range sizes {
		cfg.Workers = size
		for _, variant := range []string{"azure", "azure-pooled", "azure-oracle"} {
			cfg.Scenario = variant
			book, err := lab.Compare(cfg)
			if err != nil {
				return err
			}
			if audit {
				if err := writeRows(w, book); err != nil {
					return err
				}
				continue
			}
			for _, r := range book.Runs {
				x := r.Overall
				latency := "-"
				if x.FirstP95 != nil {
					latency = strconv.Itoa(*x.FirstP95)
				}
				col := make(map[string]string)
				for _, g := range r.Tenants {
					col[g.Name] = fmt.Sprintf("%d/%d", g.SLOHits, g.Total)
				}
				fmt.Fprintf(&report, "%7d   %-14s %-6s %6d %7d %6d %6.2f%% %8s %12s %11s\n",
					size, variant, r.Policy, x.Completed, x.Rejected, x.SLOHits, 100*float64(x.SLOHits)/float64(x.Total), latency, col["chat"], col["code"])
			}
		}
	}
	if audit {
		w.Flush()
		return w.Error()
	}
	_, err := out.Write(report.Bytes())
	return err
}
