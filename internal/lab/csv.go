package lab

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"queueweave/internal/sim"
)

const csvDayMS = 86_400_000

// ParseCSV converts completed requests into replay inputs. The original
// queue delay must not be billed again when a new scheduling policy runs.
// Tenant aliases and request IDs follow file order, not arrival order.
func ParseCSV(data []byte) (Config, error) {
	if len(data) > MaxBytes {
		return Config{}, fmt.Errorf("CSV line %d: input exceeds 6 MiB", 1+bytes.Count(data[:MaxBytes], []byte("\n")))
	}
	if !utf8.Valid(data) {
		line := 1
		for len(data) != 0 {
			r, size := utf8.DecodeRune(data)
			if r == utf8.RuneError && size == 1 {
				break
			}
			if r == '\n' {
				line++
			}
			data = data[size:]
		}
		return Config{}, fmt.Errorf("CSV line %d: expected UTF-8", line)
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	// A 6 MiB row of only commas can make encoding/csv reserve millions
	// of field spans before it checks the header. Bound width up front.
	// Escaped quotes occur in pairs, so they cancel in this parity scan.
	quoted, line, columns := false, 1, 1
	for _, b := range data {
		switch b {
		case '"':
			quoted = !quoted
		case '\n':
			line++
			if !quoted {
				columns = 1
			}
		case ',':
			if !quoted {
				columns++
				if columns > 256 {
					return Config{}, fmt.Errorf("CSV line %d: at most 256 columns", line)
				}
			}
		}
	}
	reader := csv.NewReader(bytes.NewReader(data))
	reader.ReuseRecord = true
	header, err := reader.Read()
	if err != nil {
		return Config{}, csvReadError(err)
	}
	headerLine, _ := reader.FieldPos(0)
	cols := make(map[string]int)
	for i, field := range header {
		switch field {
		case "tenant", "arrival_ms", "start_ms", "first_output_ms", "end_ms", "cost", "deadline_ms", "status":
			if _, exists := cols[field]; exists {
				return Config{}, fmt.Errorf("CSV line %d: duplicate %s column", headerLine, field)
			}
			cols[field] = i
		}
	}
	for _, field := range []string{"tenant", "arrival_ms", "start_ms", "first_output_ms", "end_ms"} {
		if _, ok := cols[field]; !ok {
			return Config{}, fmt.Errorf("CSV line %d: missing %s column", headerLine, field)
		}
	}

	cfg := Default()
	cfg.Scenario = "custom"
	aliases := make(map[string]string)
	var arrivals []uint64
	var earliest, latest uint64
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Config{}, csvReadError(err)
		}
		line, _ := reader.FieldPos(0)
		if len(cfg.Trace) == 20_000 {
			return Config{}, fmt.Errorf("CSV line %d: at most 20000 requests", line)
		}
		tenant := row[cols["tenant"]]
		if strings.TrimSpace(tenant) == "" {
			return Config{}, fmt.Errorf("CSV line %d: tenant must not be blank", line)
		}
		alias, seen := aliases[tenant]
		if !seen {
			if len(aliases) == MaxTenants {
				return Config{}, fmt.Errorf("CSV line %d: at most %d distinct tenants", line, MaxTenants)
			}
			alias = "tenant-" + strconv.Itoa(len(aliases)+1)
			aliases[tenant] = alias
		}
		if col, ok := cols["status"]; ok && row[col] != "done" && row[col] != "completed" {
			return Config{}, fmt.Errorf("CSV line %d: status must be done or completed", line)
		}

		var arrival, start, first, end, deadline uint64
		cost := uint64(1)
		for _, field := range []struct {
			name  string
			value *uint64
		}{
			{"arrival_ms", &arrival}, {"start_ms", &start},
			{"first_output_ms", &first}, {"end_ms", &end},
			{"cost", &cost}, {"deadline_ms", &deadline},
		} {
			if col, ok := cols[field.name]; ok {
				n, err := strconv.ParseUint(row[col], 10, 63)
				if err != nil {
					return Config{}, fmt.Errorf("CSV line %d: %s must be a nonnegative 64-bit integer", line, field.name)
				}
				*field.value = n
			}
		}
		switch {
		case start < arrival:
			return Config{}, fmt.Errorf("CSV line %d: start_ms precedes arrival_ms", line)
		case first <= start:
			return Config{}, fmt.Errorf("CSV line %d: first_output_ms must be after start_ms", line)
		case end < first:
			return Config{}, fmt.Errorf("CSV line %d: end_ms precedes first_output_ms", line)
		case end-start > csvDayMS:
			return Config{}, fmt.Errorf("CSV line %d: end_ms minus start_ms exceeds %d", line, csvDayMS)
		case cost < 1 || cost > 4096:
			return Config{}, fmt.Errorf("CSV line %d: cost must be in [1,4096]", line)
		case deadline > csvDayMS:
			return Config{}, fmt.Errorf("CSV line %d: deadline_ms must be in [0,%d]", line, csvDayMS)
		}
		if len(arrivals) == 0 {
			earliest, latest = arrival, arrival
		}
		earliest, latest = min(earliest, arrival), max(latest, arrival)
		if latest-earliest > csvDayMS {
			return Config{}, fmt.Errorf("CSV line %d: arrival_ms span exceeds %d", line, csvDayMS)
		}
		arrivals = append(arrivals, arrival)
		cfg.Trace = append(cfg.Trace, sim.Request{
			ID: "req-" + strconv.Itoa(len(arrivals)), Tenant: alias,
			Cost: int(cost), ServiceMS: int(end - start), FirstMS: int(first - start), DeadlineMS: int(deadline),
		})
	}
	if len(arrivals) == 0 {
		return Config{}, fmt.Errorf("CSV line %d: expected at least one request after header", headerLine)
	}
	for i, arrival := range arrivals {
		cfg.Trace[i].AtMS = int(arrival - earliest)
	}
	return cfg, nil
}

// Never echo the offending cell, a user-defined header or a parser's raw error.
func csvReadError(err error) error {
	var issue *csv.ParseError
	if errors.As(err, &issue) {
		if errors.Is(err, csv.ErrFieldCount) {
			return fmt.Errorf("CSV line %d: column count differs from header", issue.Line)
		}
		return fmt.Errorf("CSV line %d: malformed quoting", issue.Line)
	}
	return errors.New("CSV line 1: expected a header with tenant, arrival_ms, start_ms, first_output_ms and end_ms")
}
