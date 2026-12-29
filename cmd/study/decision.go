package main

import (
	"bytes"
	"fmt"
	"io"
	"strconv"

	"queueweave/internal/arrival"
	"queueweave/internal/lab"
	"queueweave/internal/sim"
)

// See docs/decision-plan.md. Weight zero denotes FIFO, the fallback.
// Selection and verification receive different windows, with no queue carryover.
type outcome struct {
	weight              int
	overall, chat, code lab.Metrics
}

func evaluate(cfg lab.Config, weight int) (outcome, error) {
	policy := "fifo"
	if weight != 0 {
		policy = "drr"
		cfg.Weights = map[string]int{"chat": weight}
	}
	book, err := lab.Compare(cfg)
	if err != nil {
		return outcome{}, err
	}
	for _, run := range book.Runs {
		if run.Policy != policy {
			continue
		}
		x := outcome{weight: weight, overall: run.Overall}
		for _, t := range run.Tenants {
			switch t.Name {
			case "chat":
				x.chat = t.Metrics
			case "code":
				x.code = t.Metrics
			}
		}
		if x.chat.Total == 0 || x.code.Total == 0 || x.chat.Total+x.code.Total != x.overall.Total {
			return outcome{}, fmt.Errorf("expected chat and code cohorts")
		}
		return x, nil
	}
	return outcome{}, fmt.Errorf("policy %s missing", policy)
}

func better(x, best outcome) bool {
	if x.overall.SLOHits != best.overall.SLOHits {
		return x.overall.SLOHits > best.overall.SLOHits
	}
	if x.overall.Rejected != best.overall.Rejected {
		return x.overall.Rejected < best.overall.Rejected
	}
	return x.weight < best.weight
}

func choose(base outcome, candidates []outcome) outcome {
	best := base
	for _, x := range candidates {
		if x.chat.SLOHits >= base.chat.SLOHits && better(x, best) {
			best = x
		}
	}
	return best
}

func passes(base, chosen outcome) bool {
	return chosen.weight != 0 && chosen.overall.SLOHits > base.overall.SLOHits && chosen.chat.SLOHits >= base.chat.SLOHits
}

func section(b *bytes.Buffer, label string, rows []sim.Request, weights []int) ([]outcome, error) {
	c := lab.Config{Scenario: "custom", Workers: 12, Queue: 96, Quantum: 8, TargetMS: 500, Trace: rows}
	fmt.Fprintf(b, "\n%s (%d arrivals)\n", label, len(rows))
	fmt.Fprintln(b, "Policy   Chat wt  Chat hits   Code hits   All hits   Rate     Reject   TTFT p95 ms")
	results := make([]outcome, 0, len(weights))
	for _, weight := range weights {
		d, err := evaluate(c, weight)
		if err != nil {
			return nil, err
		}
		results = append(results, d)
		method, w := "DRR", strconv.Itoa(weight)
		if weight == 0 {
			method, w = "FIFO", "-"
		}
		p95 := "-"
		if d.overall.FirstP95 != nil {
			p95 = strconv.Itoa(*d.overall.FirstP95)
		}
		fmt.Fprintf(b, "%-6s %9s %5d/%-5d %5d/%-5d %9d %6.2f%% %8d %13s\n",
			method, w, d.chat.SLOHits, d.chat.Total, d.code.SLOHits, d.code.Total, d.overall.SLOHits, 100*float64(d.overall.SLOHits)/float64(d.overall.Total), d.overall.Rejected, p95)
	}
	return results, nil
}

func checkDecision(out io.Writer) error {
	var b bytes.Buffer
	fmt.Fprintf(&b, "QueueWeave %s | Azure 2023 public arrivals | simulated durations\n", lab.Version)
	fmt.Fprintln(&b, "12 workers, 96 waiting slots, quantum 8, code weight 1, TTFT target 500 ms.")
	fmt.Fprintln(&b, "Maximize all hits subject to at least FIFO chat hits. Tie: fewer rejections, then lower weight.")
	fmt.Fprintln(&b, "FIFO has weight 0 in the selection rule. P95 includes completions only.")
	train, err := arrival.Build("tenant")
	if err != nil {
		return err
	}
	observations, err := section(&b, "Selection 18:19:04-18:27:04", train, []int{0, 1, 2, 3, 4, 6, 8, 12, 16, 24})
	if err != nil {
		return err
	}
	winner := choose(observations[0], observations[1:])
	fmt.Fprintf(&b, "Frozen chat weight = %d (0 means FIFO)\n", winner.weight)

	// The holdout is not loaded or scored until the weight is frozen.
	later, err := arrival.Later()
	if err != nil {
		return err
	}
	fixed := []int{0, 1}
	if winner.weight > 1 {
		fixed = append(fixed, winner.weight)
	}
	check, err := section(&b, "Later window 18:27:04-18:35:04", later, fixed)
	if err != nil {
		return err
	}
	base, selected := check[0], check[0]
	for _, x := range check {
		if x.weight == winner.weight {
			selected = x
		}
	}
	fmt.Fprintf(&b, "Against FIFO: chat hits %+d, code hits %+d, total hits %+d, rejections %+d.\n",
		selected.chat.SLOHits-base.chat.SLOHits, selected.code.SLOHits-base.code.SLOHits,
		selected.overall.SLOHits-base.overall.SLOHits, selected.overall.Rejected-base.overall.Rejected)
	verdict := "FAIL"
	if passes(base, selected) {
		verdict = "PASS"
	}
	fmt.Fprintf(&b, "Holdout criterion: %s. One adjacent time block, simulated service, no production guarantee.\n", verdict)
	_, err = out.Write(b.Bytes())
	return err
}
