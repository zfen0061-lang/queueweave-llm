package main

import (
	"bytes"
	"encoding/csv"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestFixedWindow(t *testing.T) {
	var b bytes.Buffer
	if err := run([]string{"-azure", "-csv", "-workers", "12"}, &b, io.Discard); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&b).ReadAll()
	if err != nil || len(rows) != 1+3*3*3 {
		t.Fatalf("rows %d err %v", len(rows), err)
	}
	// The arrivals, service times and order are fixed. Only DRR uses cost.
	for i, r := range rows[1:] {
		if r[2] != "" || r[4] != "12" || r[11] != map[string]string{"all": "3784", "chat": "2365", "code": "1419"}[r[10]] {
			t.Fatal(r)
		}
		if i >= 9 {
			baseline := rows[1+i%9]
			if r[3] == baseline[3] {
				t.Fatal("cost model changed but trace is identical")
			}
			if r[9] != "drr" && !slices.Equal(r[9:], baseline[9:]) {
				t.Fatalf("cost changed %s outcome", r[9])
			}
		}
	}
	b.Reset()
	if err := run([]string{"-azure", "-workers", "12"}, &b, io.Discard); err != nil || !strings.Contains(b.String(), "hindsight") {
		t.Fatal(err, b.String())
	}
	for _, flag := range []string{"-start", "-seeds"} {
		if run([]string{"-azure", flag, "1"}, io.Discard, io.Discard) == nil {
			t.Fatal(flag)
		}
	}
}
