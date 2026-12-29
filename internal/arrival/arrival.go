// Package arrival maps recorded arrivals and token counts to synthetic service times.
package arrival

import (
	_ "embed"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"queueweave/internal/sim"
)

//go:embed data/code.csv
var codeCSV string

//go:embed data/conv.csv
var convCSV string

//go:embed data/later-code.csv
var laterCodeCSV string

//go:embed data/later-conv.csv
var laterConvCSV string

type capture struct{ code, conv string }

type arrival struct {
	at                time.Time
	tenant            string
	prompt, generated int64
}

// Build replays eight minutes after a two-minute calibration prefix. The
// tenant and pooled modes estimate output length from the prefix alone.
// Oracle uses the actual output length and is only a hindsight comparison.
func Build(mode string) ([]sim.Request, error) {
	return build(mode, codeCSV, convCSV)
}

// Later starts a separate eight-minute trace at 18:27:04. It keeps the
// original tenant calibration and learns nothing from the selection block.
func Later() ([]sim.Request, error) {
	return window("tenant", capture{codeCSV, convCSV}, &capture{laterCodeCSV, laterConvCSV})
}

func build(mode, code, conv string) ([]sim.Request, error) {
	return window(mode, capture{code, conv}, nil)
}

func (c capture) read(start, end time.Time) ([]arrival, error) {
	var rows []arrival
	// Reading code first also breaks exact timestamp ties in the stable sort.
	for _, src := range []struct{ tenant, data string }{{"code", c.code}, {"chat", c.conv}} {
		r := csv.NewReader(strings.NewReader(src.data))
		r.ReuseRecord = true
		header, err := r.Read()
		if err != nil || !slices.Equal(header, []string{"TIMESTAMP", "ContextTokens", "GeneratedTokens"}) {
			return nil, fmt.Errorf("%s: invalid CSV header", src.tenant)
		}
		for n := 2; ; n++ {
			fields, err := r.Read()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("%s row %d: %w", src.tenant, n, err)
			}
			// Parse retains fractional seconds even with a whole-second layout.
			at, err := time.Parse(time.DateTime, fields[0])
			if err != nil {
				return nil, fmt.Errorf("%s row %d: %w", src.tenant, n, err)
			}
			if at.Before(start) || !at.Before(end) {
				continue
			}
			ctx, errCtx := strconv.ParseInt(fields[1], 10, 32)
			out, errOut := strconv.ParseInt(fields[2], 10, 32)
			if errCtx != nil || ctx < 0 || errOut != nil || out < 1 {
				return nil, fmt.Errorf("%s row %d: invalid token counts", src.tenant, n)
			}
			rows = append(rows, arrival{at, src.tenant, 12 + (ctx+63)/64, out})
		}
	}
	return rows, nil
}

func window(mode string, original capture, later *capture) ([]sim.Request, error) {
	if mode != "tenant" && mode != "pooled" && mode != "oracle" {
		return nil, fmt.Errorf("invalid estimator %q: use tenant, pooled or oracle", mode)
	}
	start := time.Date(2023, 11, 16, 18, 17, 4, 0, time.UTC)
	cut := start.Add(2 * time.Minute)
	training, err := original.read(start, cut)
	if err != nil {
		return nil, err
	}
	group := func(tenant string) string {
		if mode == "pooled" {
			return "all"
		}
		return tenant
	}
	history := make(map[string][]int64)
	for _, row := range training {
		key := group(row.tenant)
		history[key] = append(history[key], row.generated)
	}
	median := make(map[string]int64)
	for key, values := range history {
		slices.Sort(values)
		median[key] = values[(len(values)-1)/2]
	}
	const span = 8 * time.Minute
	evaluation := original
	if later != nil {
		cut = cut.Add(span)
		evaluation = *later
	}
	rows, err := evaluation.read(cut, cut.Add(span))
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errors.New("empty evaluation window")
	}
	slices.SortStableFunc(rows, func(a, b arrival) int { return a.at.Compare(b.at) })
	prefix := map[string]string{"code": "K", "chat": "C"}
	count := make(map[string]int)
	requests := make([]sim.Request, len(rows))
	for i, row := range rows {
		estimate := median[group(row.tenant)]
		if mode == "oracle" {
			estimate = row.generated
		}
		if estimate == 0 {
			return nil, fmt.Errorf("%s: empty calibration window", row.tenant)
		}
		service := row.prompt + 8*row.generated
		cost := (row.prompt + 8*estimate + 9) / 10
		if cost > 4096 || service > 86_400_000 {
			return nil, fmt.Errorf("%s at %s exceeds replay limits", row.tenant, row.at)
		}
		count[row.tenant]++
		requests[i] = sim.Request{
			ID:     fmt.Sprintf("%s-%04d", prefix[row.tenant], count[row.tenant]),
			Tenant: row.tenant, AtMS: int(row.at.Sub(cut).Milliseconds()),
			FirstMS: int(row.prompt + 8), ServiceMS: int(service), Cost: int(cost),
		}
	}
	return requests, nil
}
