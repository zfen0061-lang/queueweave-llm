package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"queueweave/internal/lab"
	"testing"
)

func TestCSVCommandRoundTrip(t *testing.T) {
	csv, err := os.ReadFile("../../examples/timings.csv")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "demo trace.CSV")
	if err = os.WriteFile(file, csv, 0600); err != nil {
		t.Fatal(err)
	}
	actual := commandOutput(t, "replay", "-in", file, "-format", "json")
	expected, err := lab.ReplayCSV(csv)
	var compact bytes.Buffer
	if err != nil || json.Compact(&compact, actual) != nil || !bytes.Equal(compact.Bytes(), expected) {
		t.Fatal("CSV through CLI disagrees with library")
	}
	args := []string{"replay", "-in", file, "-workers", "1", "-queue", "4", "-quantum", "4", "-target-ms", "65", "-format"}
	cfg := commandOutput(t, append(args, "config")...)
	var c lab.Config
	if err := json.Unmarshal(cfg, &c); err != nil || c.TargetMS != 65 || c.Queue != 4 || c.Workers != 1 || c.Quantum != 4 || len(c.Trace) != 5 {
		t.Fatalf("tuned CSV configuration mismatch: %v", err)
	}
	frozen := commandOutput(t, "replay", "-in", writeInput(t, cfg), "-format", "json")
	if !bytes.Equal(frozen, commandOutput(t, append(args, "json")...)) {
		t.Fatal("frozen CSV changed the report")
	}
	for _, flag := range []string{"-seed", "-scenario"} {
		if err := run([]string{"replay", "-in", file, flag, "12"}, &bytes.Buffer{}); err == nil {
			t.Fatalf("ignored incompatible %s", flag)
		}
	}
}
