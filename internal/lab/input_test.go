package lab

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"queueweave/internal/sim"
)

func TestUnambiguousInputs(t *testing.T) {
	// Duplicate checks compare decoded keys, including JSON escape sequences.
	for _, src := range []string{
		`{"workers":1,"workers":2}`, `{"s\u0065ed":9,"seed":9}`, `{"Seed":42}`,
		`{"trace":[],"trace":[]}`, `{"Weights":{}}`, `{"weights":null}`,
		`{"weights":{"a":2,"a":3}}`, `{"weights":{"\u7532":1,"甲":2}}`,
		`{"weights":{"a":null}}`, `{"weights":{"a":2.1}}`, `{"weights":[]}`,
		`{"trace":[{"cost":2,"cost":1}]}`, `[{"id":"x","\u0069d":"y"}]`,
		`{"trace":[{"Tenant":"a"}]}`, `[{"FIRST_MS":2}]`, `[{"extra":3}]`,
		`[null]`, `[{"at_ms":null}]`, `{"trace":[{"deadline_ms":null}]}`,
		`[{"id":null}]`, `[{"cost":"1"}]`, `{"trace":{}}`, `{"seed":1e3}`,
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("accepted ambiguous input %s", src)
		}
	}
}

func TestInputDefaultsAndFieldOrder(t *testing.T) {
	const trace = `[{"\u0069d":"1","tenant":"甲","cost":1,"first_ms":2,"service_ms":3}]`
	want := Default()
	want.Scenario = "custom"
	want.Trace = []sim.Request{{ID: "1", Tenant: "甲", Cost: 1, FirstMS: 2, ServiceMS: 3}}
	for _, src := range []string{trace, `{"trace":` + trace + `}`, `{"trace":` + trace + `,"scenario":"custom"}`} {
		got, err := Parse([]byte(src))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %+v, err=%v", src, got, err)
		}
	}
	// Tenant names are data. Unlike configuration keys, case is significant.
	want.Weights = map[string]int{"C": 1, "c": 2}
	want.Seed = 0
	src := `{"seed":0,"weights":{"C":1,"c":2},"trace":` + trace + `}`
	if got, err := Parse([]byte(src)); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: got %+v, err=%v", src, got, err)
	}
}

func TestMalformedInput(t *testing.T) {
	deep := strings.Repeat("[", 20_000) + strings.Repeat("]", 20_000)
	for _, src := range []string{
		deep, `{"workers":` + deep + `}`, `{"trace":[}`, `[{},]`, `{"seed":}`,
		`[{"id":"`, `{"weights":{"a":1`, `{"trace":[] } null`, `[] {}`, `{"seed":0,}`,
		"{\"scenario\":\"\xff\"}",
		`[1,2,3]`, `[{"cost":[]}]`, `{"weights":{"a":{}}}`,
		`[` + strings.Repeat(`{},`, 20_000) + `{}]`,
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("accepted malformed JSON: %.50s", src)
		}
	}
}

func TestInputQuotesAndRowBoundaries(t *testing.T) {
	src := `{
		"\u0074race" : [{"id":"a\\","tenant":"甲"},{"id":"\"}]null : [","tenant":"乙"}],
		"weights" : {"\"a\\": 2}, "scenario" : "steady"
	}`
	got, err := Parse([]byte(src))
	if err != nil || got.Scenario != "steady" || len(got.Trace) != 2 ||
		got.Trace[0].ID != "a\\" || got.Trace[1].ID != `"}]null : [` || got.Weights[`"a\`] != 2 {
		t.Fatalf("syntax inside quoted data changed the configuration: %+v, err=%v", got, err)
	}
}

func FuzzParse(f *testing.F) {
	for _, src := range []string{
		`{"trace":[{"id":"\\"}],"weights":{"\u0061":1}}`, `[{"id":"a","tenant":"甲"}]`,
		`{"seed":1,"\u0073eed":2}`, `{"weights":{"x":null}}`, `[{"id":"\`, `[[]]`,
	} {
		f.Add([]byte(src))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		got, err := Parse(data)
		if err != nil {
			return
		}
		wire, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if len(wire) > MaxBytes {
			return // Explicit defaults or JSON escapes may expand the document.
		}
		again, err := Parse(wire)
		if err != nil {
			t.Fatal(err)
		}
		if next, err := json.Marshal(again); err != nil || !bytes.Equal(wire, next) {
			t.Fatal("normalized configuration changed on second parse")
		}
	})
}

func BenchmarkParseTrace(b *testing.B) {
	c := Default()
	c.Scenario = "custom"
	c.Trace = make([]sim.Request, 20_000)
	for i := range c.Trace {
		c.Trace[i] = sim.Request{ID: strconv.Itoa(i), Tenant: "chat", Cost: 1, AtMS: i, FirstMS: 1, ServiceMS: 4}
	}
	data, err := json.Marshal(c)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.SetBytes(int64(len(data)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}
