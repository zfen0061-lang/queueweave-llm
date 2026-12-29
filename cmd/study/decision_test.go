package main

import (
	"bytes"
	"io"
	"os"
	"testing"

	"queueweave/internal/lab"
)

// Compare with the frozen result without changing the selection rule.
func TestRecordedDecision(t *testing.T) {
	want, err := os.ReadFile("../../evidence/decision.txt")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run([]string{"-decision"}, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out.Bytes(), bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))) {
		t.Fatal("decision report changed, review the frozen inputs and rule before updating the reference")
	}
}

func candidate(weight, chat, code, rejected int) outcome {
	return outcome{weight: weight, overall: lab.Metrics{SLOHits: chat + code, Rejected: rejected}, chat: lab.Metrics{SLOHits: chat}, code: lab.Metrics{SLOHits: code}}
}
func TestDecisionRule(t *testing.T) {
	base := candidate(0, 40, 20, 4)
	fast := candidate(1, 39, 60, 0)
	tie := candidate(2, 40, 20, 4)
	a := candidate(3, 41, 21, 3)
	b := candidate(4, 40, 22, 2)
	c := candidate(6, 41, 21, 2)
	for _, test := range []struct {
		in   []outcome
		want int
	}{
		{nil, 0}, {[]outcome{fast, tie}, 0}, {[]outcome{a, fast}, 3}, {[]outcome{c, b, a}, 4}, {[]outcome{a, b, c}, 4},
		{[]outcome{candidate(7, 40, 20, 1)}, 7}, {[]outcome{a, candidate(8, 40, 23, 6)}, 8},
	} {
		if x := choose(base, test.in); x.weight != test.want {
			t.Fatal(x, test.want)
		}
	}
	if !passes(base, a) || passes(base, base) || passes(base, fast) || passes(base, tie) {
		t.Fatal("holdout rule")
	}
	if run([]string{"-decision", "-workers", "12"}, io.Discard, io.Discard) == nil {
		t.Fatal("changed frozen settings")
	}
}
