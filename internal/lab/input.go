package lab

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
)

// Track the exact keys of a small object without a new map per trace row.
type fields struct {
	names []string
	seen  uint16
}

func (f *fields) add(name []byte) error {
	idx := slices.Index(f.names, string(name))
	if idx == -1 {
		return fmt.Errorf("unknown field %q", name)
	}
	bit := uint16(1 << idx)
	if f.seen&bit != 0 {
		return fmt.Errorf("duplicate field %q", name)
	}
	f.seen |= bit
	return nil
}

type inputShape struct {
	hasScenario bool
	rows        int
}

// Check the original keys before Unmarshal can fold case, overwrite a
// duplicate or silently preserve a default on null. Bound nesting here,
// before even json.Valid, since recursive decoders can exhaust a WASM stack.
// Unmarshal performs the full single-document syntax and type checks.
func checkFields(raw []byte) (shape inputShape, err error) {
	config := fields{names: []string{"scenario", "seed", "workers", "queue", "per_tenant", "quantum", "target_ms", "weights", "trace"}}
	request := fields{names: []string{"id", "tenant", "cost", "at_ms", "service_ms", "first_ms", "deadline_ms"}}
	weights := make(map[string]bool)
	const (
		root = iota
		trace
		row
		weightMap
	)
	scope := root
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		// Reject scalar arrays before Unmarshal can allocate a row per value.
		if scope == trace && ch > ' ' && ch != ',' && ch != '{' && ch != ']' {
			return shape, errors.New("each trace row must be an object")
		}
		switch ch {
		case '[':
			if scope != root {
				return shape, errors.New("unexpected nested array")
			}
			scope = trace
		case ']':
			scope = root
		case '{':
			switch {
			case i == 0:
				continue
			case scope == trace:
				shape.rows++
				if shape.rows > 20_000 {
					return shape, errors.New("trace requires 1 to 20000 requests")
				}
				scope, request.seen = row, 0
			case scope == root:
				scope = weightMap
			default:
				return shape, errors.New("unexpected nested object")
			}
		case '}':
			if scope == row {
				scope = trace
			} else {
				scope = root
			}
		case 'n': // Only null contains n outside strings.
			return shape, errors.New("null values are not allowed")
		case '"':
			name, end, err := readKey(raw, i)
			if err != nil {
				return shape, err
			}
			i = end
			if name == nil {
				continue
			}
			switch scope {
			case root:
				if err := config.add(name); err != nil {
					return shape, err
				}
				shape.hasScenario = shape.hasScenario || string(name) == "scenario"
			case row:
				if err := request.add(name); err != nil {
					return shape, fmt.Errorf("row %d: %w", shape.rows, err)
				}
			case weightMap:
				if weights[string(name)] {
					return shape, fmt.Errorf("duplicate weight %q", name)
				}
				if len(weights) == MaxTenants {
					return shape, errors.New("at most 64 weight overrides")
				}
				weights[string(name)] = true
			}
		}
	}
	return shape, nil
}

// Skip string values, and decode escaped names so "\u0069d" equals "id".
func readKey(raw []byte, start int) ([]byte, int, error) {
	end, escaped := start+1, false
	for end < len(raw) && raw[end] != '"' {
		if raw[end] == '\\' {
			escaped = true
			end++
		}
		end++
	}
	if end >= len(raw) {
		return nil, end, errors.New("unterminated JSON string")
	}
	j := end + 1
	for j < len(raw) && raw[j] <= ' ' {
		j++
	}
	if j == len(raw) || raw[j] != ':' {
		return nil, end, nil
	}
	if !escaped {
		return raw[start+1 : end], end, nil
	}
	var key string
	err := json.Unmarshal(raw[start:end+1], &key)
	return []byte(key), end, err
}
