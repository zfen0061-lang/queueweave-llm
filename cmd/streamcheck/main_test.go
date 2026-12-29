package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"queueweave/internal/gateway"
)

func TestLocalGateway(t *testing.T) {
	for _, policy := range []string{"fifo", "rr", "drr"} {
		t.Run(policy, func(t *testing.T) {
			var out bytes.Buffer
			if err := execute([]string{"-policy", policy, "-requests", "24", "-workers", "2"}, &out, io.Discard); err != nil {
				t.Fatal(err)
			}
			var r report
			if err := json.Unmarshal(out.Bytes(), &r); err != nil {
				t.Fatal(err)
			}
			if !r.Released || r.Workers != 2 || r.Clients != 24 || r.Requests != 24 || r.Policy != policy ||
				r.Completed+r.TimedOut+r.Rejected != r.Requests || r.BeforeAdmission > r.TimedOut ||
				r.TTFT.Samples < r.Completed || r.TTFT.Samples > r.Completed+r.TimedOut ||
				r.Tokens < r.TTFT.Samples {
				t.Fatal(out.String())
			}
			if r.TTFT.Samples > 0 && (r.TTFT.P50 == nil || r.TTFT.P95 == nil || *r.TTFT.P50 > *r.TTFT.P95) {
				t.Fatal(out.String())
			}
		})
	}
}

func TestCLIValidation(t *testing.T) {
	for _, args := range [][]string{
		{"-policy", "invalid"}, {"-workers", "0"}, {"-workers", "129"}, {"-requests", "0"}, {"-requests", "4097"},
		{"-workers", "NaN"}, {"-url", "http://example.invalid"}, {"trailing"},
	} {
		if err := execute(args, io.Discard, io.Discard); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	if err := execute([]string{"-h"}, io.Discard, io.Discard); !errors.Is(err, flag.ErrHelp) {
		t.Fatal(err)
	}
}

func wrap(name, fields string) string {
	return fmt.Sprintf("event: %s\ndata: {\"tenant\":\"chat\",\"id\":\"s-5\",\"queue_ms\":2,%s}\n\n", name, fields)
}

func TestCompleteAndPartialStreams(t *testing.T) {
	token1 := wrap("token", "\"index\":1,\"text\":\"tok-1\"")
	token2 := wrap("token", "\"index\":2,\"text\":\"tok-2\"")
	for _, tc := range []struct {
		raw, status string
		tokens      int
	}{
		{token1 + token2 + wrap("done", "\"tokens\":2"), "done", 2},
		{token1 + wrap("timeout", "\"tokens\":1"), "timeout", 1},
		{wrap("timeout", "\"tokens\":0"), "timeout", 0},
	} {
		got, err := readEvents(strings.NewReader(tc.raw), workload{Tenant: "chat", Tokens: 2}, "s-5", 2, time.Now())
		if err != nil || got.status != tc.status || got.tokens != tc.tokens || got.id != "s-5" {
			t.Errorf("got %+v, err=%v", got, err)
		}
	}
}

func TestProtocolViolations(t *testing.T) {
	one := wrap("token", "\"index\":1,\"text\":\"tok-1\"")
	end := wrap("done", "\"tokens\":1")
	good := one + end
	for name, raw := range map[string]string{
		"truncated":             one,
		"blank":                 "",
		"missing token":         end,
		"duplicate":             one + good,
		"wrong order":           strings.Replace(good, "\"index\":1", "\"index\":2", 1),
		"corrupt text":          strings.Replace(good, "tok-1", "bad-1", 1),
		"misrouted":             strings.Replace(good, "chat", "tools", 1),
		"changed ID":            strings.Replace(good, "s-5", "s-7", 1),
		"changed wait":          strings.Replace(good, "queue_ms\":2", "queue_ms\":3", 1),
		"extra event":           good + end,
		"unknown event":         strings.Replace(good, "event: token", "event: bogus", 1),
		"unframed":              strings.Replace(good, "\n\n", "\n", 1),
		"malformed JSON":        strings.Replace(good, "{", "!", 1),
		"bad field":             strings.Replace(good, "event:", "bad:", 1),
		"inconsistent terminal": one + wrap("timeout", "\"tokens\":0"),
		"timeout after last":    one + wrap("timeout", "\"tokens\":1"),
		"omitted count":         wrap("timeout", "\"elapsed_ms\":1"),
		"long record":           strings.Repeat("x", 100000),
	} {
		if _, err := readEvents(strings.NewReader(raw), workload{Tenant: "chat", Tokens: 1}, "s-5", 2, time.Now()); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestResponseClassification(t *testing.T) {
	for _, tc := range []struct {
		code             int
		kind, id, status string
	}{
		{429, "queue_full", "", "rejected"}, {429, "tenant_full", "", "rejected"},
		{504, "queue_timeout", "s-1", "timeout"}, {504, "queue_timeout", "", "timeout"},
		{503, "shutdown", "", ""}, {429, "strange", "", ""}, {200, "", "", ""},
	} {
		r := &http.Response{StatusCode: tc.code, Header: http.Header{},
			Body: io.NopCloser(strings.NewReader(fmt.Sprintf("{\"error\":%q}", tc.kind)))}
		r.Header.Set("X-QueueWeave-ID", tc.id)
		got, err := readResponse(r, sample(0), time.Now())
		if (err == nil) != (tc.status != "") || got.status != tc.status || got.id != tc.id {
			t.Errorf("%+v got %+v %v", tc, got, err)
		}
	}
}

func TestNearestRank(t *testing.T) {
	if got := percentiles(nil); got != (timings{}) {
		t.Fatal(got)
	}
	ds := []time.Duration{4 * time.Millisecond, 1010 * time.Microsecond, 3 * time.Millisecond, 2 * time.Millisecond}
	p := percentiles(ds)
	if p.Samples != 4 || *p.P50 != 2 || *p.P95 != 4 {
		t.Fatal(p)
	}
	p = percentiles(ds[:1])
	if *p.P50 != 1.01 || *p.P95 != 1.01 {
		t.Fatal(p)
	}
}

func TestAccounting(t *testing.T) {
	records := []observation{
		{id: "x", status: "done", tokens: 3, first: 2 * time.Millisecond},
		{id: "y", status: "timeout", tokens: 1, first: time.Millisecond},
		{id: "z", status: "timeout"},
		{status: "timeout"},
		{status: "rejected"},
	}
	stats := gateway.Stats{Policy: "rr", Workers: 2, Admitted: 3, TimedOut: 2, Completed: 1, Rejected: 1}
	got, err := reconcile(records, stats, 5)
	if err != nil || got.BeforeAdmission != 1 || got.TimedOut != 3 || got.TTFT.Samples != 2 || got.Tokens != 4 || !got.Released {
		t.Fatal(got, err)
	}
	for _, change := range []func(*gateway.Stats){
		func(s *gateway.Stats) { s.Active = 1 },
		func(s *gateway.Stats) { s.Waiting = 1 },
		func(s *gateway.Stats) { s.Admitted++ },
		func(s *gateway.Stats) { s.Completed-- },
		func(s *gateway.Stats) { s.Rejected++ },
		func(s *gateway.Stats) { s.Closed = true },
		func(s *gateway.Stats) { s.Canceled++ },
	} {
		invalid := stats
		change(&invalid)
		if _, err := reconcile(records, invalid, 5); err == nil {
			t.Errorf("accepted %+v", invalid)
		}
	}
	records[2].id = "x"
	if _, err := reconcile(records, stats, 5); err == nil {
		t.Error("accepted duplicate ID")
	}
	records[0].status = "other"
	if _, err := reconcile(records, stats, 5); err == nil {
		t.Error("accepted unknown outcome")
	}
	records[0].err = io.ErrUnexpectedEOF
	if _, err := reconcile(records, stats, 5); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal(err)
	}
}
