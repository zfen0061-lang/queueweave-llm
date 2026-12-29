package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"queueweave/internal/lab"
	"queueweave/internal/sim"
)

func commandOutput(t *testing.T, args ...string) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := run(args, &out); err != nil {
		t.Fatalf("%q: %v", args, err)
	}
	return out.Bytes()
}

func writeInput(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input with spaces.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestHelpAndVersion(t *testing.T) {
	for _, alias := range []string{"help", "-h", "--help"} {
		output := string(commandOutput(t, alias))
		if !strings.Contains(output, "replay") || !strings.Contains(output, "serve") {
			t.Errorf("help %q: %q", alias, output)
		}
	}
	for _, cmd := range []string{"serve", "replay"} {
		if err := run([]string{cmd, "-h"}, &bytes.Buffer{}); !errors.Is(err, flag.ErrHelp) {
			t.Errorf("%s -h: %v", cmd, err)
		}
	}
	for _, alias := range []string{"version", "--version"} {
		if v := strings.TrimSpace(string(commandOutput(t, alias))); v != lab.Version {
			t.Errorf("version %q = %q", alias, v)
		}
	}
}

// A frozen configuration must stay reproducible even if the preset generator changes.
func TestPresetRoundTrip(t *testing.T) {
	opts := []string{"replay", "-scenario", "deadline", "-seed", "93", "-target-ms", "237",
		"-workers", "3", "-queue", "11", "-per-tenant", "4", "-quantum", "7", "-format"}
	var initial, replayed lab.Comparison
	if err := json.Unmarshal(commandOutput(t, append(opts, "json")...), &initial); err != nil {
		t.Fatal(err)
	}
	if len(initial.Trace) == 0 || len(initial.Runs) != 3 || initial.Version != lab.Version {
		t.Fatal("incomplete comparison")
	}
	doc := commandOutput(t, append(opts, "config")...)
	var frozen lab.Config
	if err := json.Unmarshal(doc, &frozen); err != nil {
		t.Fatal(err)
	}
	if frozen.Scenario != "custom" || frozen.Seed != 93 || frozen.TargetMS != 237 ||
		frozen.Queue != 11 || frozen.PerTenant != 4 || frozen.Quantum != 7 || frozen.Workers != 3 ||
		!reflect.DeepEqual(frozen.Trace, initial.Trace) {
		t.Fatal("frozen configuration lost input or tuning")
	}
	fromFile := commandOutput(t, "replay", "-in", writeInput(t, doc), "-format", "json")
	if err := json.Unmarshal(fromFile, &replayed); err != nil {
		t.Fatal(err)
	}
	if initial.Digest != replayed.Digest || !reflect.DeepEqual(initial.Runs, replayed.Runs) {
		t.Fatal("a frozen run changed the ordered trace or results")
	}
	var raw []sim.Request
	if err := json.Unmarshal(commandOutput(t, append(opts, "trace")...), &raw); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(raw, initial.Trace) {
		t.Fatal("trace export changed request order or content")
	}
}

func TestLargeReplayExports(t *testing.T) {
	// At the row limit, pretty-printing or HTML escaping alone can push an
	// otherwise replayable trace past 6 MiB. Omitted defaults can also make
	// even the compact export too large. Never leave a partial file behind.
	for _, tc := range []struct {
		prefix string
		tooBig bool
	}{
		{strings.Repeat(`"`, 54) + strings.Repeat("<", 24), false},
		{strings.Repeat(`"`, 82), true},
	} {
		var input bytes.Buffer
		input.WriteByte('[')
		rows := make([]sim.Request, 20_000)
		tenant := strings.Repeat("t", 64)
		for i := range rows {
			if i > 0 {
				input.WriteByte(',')
			}
			id := fmt.Sprintf("%s%d", tc.prefix, i)
			rows[i] = sim.Request{ID: id, Tenant: tenant, Cost: 1, ServiceMS: 2, FirstMS: 1}
			fmt.Fprintf(&input, `{"id":%q,"tenant":%q,"cost":1,"service_ms":2,"first_ms":1}`, id, tenant)
		}
		input.WriteByte(']')
		path := writeInput(t, input.Bytes())
		for _, format := range []string{"config", "trace"} {
			var out bytes.Buffer
			err := run([]string{"replay", "-in", path, "-format", format}, &out)
			if tc.tooBig {
				if err == nil || !strings.Contains(err.Error(), "export") || out.Len() != 0 {
					t.Errorf("oversize %s: wrote %d bytes, err=%v", format, out.Len(), err)
				}
				continue
			}
			if err != nil {
				t.Fatalf("export %s: %v", format, err)
			}
			cfg, err := lab.Parse(out.Bytes())
			if err != nil || !slices.Equal(cfg.Trace, rows) {
				t.Errorf("re-import %s (%d bytes): got %d rows, err=%v", format, out.Len(), len(cfg.Trace), err)
			}
		}
	}
}

func TestCLINoCompletedLatency(t *testing.T) {
	input := writeInput(t, []byte(`[{"id":"a","tenant":"测试","cost":1,"at_ms":0,"service_ms":10,"first_ms":1,"deadline_ms":2}]`))
	out := string(commandOutput(t, "replay", "-in", input))
	// Every policy emitted a token but the request did not finish.
	for _, policy := range []string{"fifo", "rr", "drr"} {
		var row []string
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, policy) {
				row = strings.Fields(line)
			}
		}
		if len(row) < 7 || strings.Join(row[1:7], " ") != "1 0 1 0 0.0% n/a" {
			t.Errorf("%s table row: %q", policy, row)
		}
	}
}

func TestBadFlagsAndFiles(t *testing.T) {
	path := writeInput(t, []byte("{}"))
	for _, args := range [][]string{
		{"unknown"}, {"replay", "trailing"}, {"replay", "-scenario", "typo"}, {"replay", "-format", "typo"},
		{"replay", "-seed", "not-an-int"}, {"replay", "-workers", "0"}, {"replay", "-queue", "0"},
		{"replay", "-in", path, "-workers", "4"}, {"replay", "-in", path, "-scenario", "burst"},
		{"replay", "-in", path + ".absent"}, {"replay", "-in", writeInput(t, []byte(`{"typo":1}`))},
		{"serve", "-port", "-1"}, {"serve", "-port", "65536"}, {"serve", "trailing"},
		{"serve", "-workers", "0"}, {"serve", "-policy", "unknown"},
	} {
		var output bytes.Buffer
		if err := run(args, &output); err == nil || output.Len() != 0 {
			t.Errorf("%q: want error and no result, got %v and %d bytes", args, err, output.Len())
		}
	}
}

func TestTooLargeInputCannotBeMistakenForValidPrefix(t *testing.T) {
	// A complete document exactly at the limit is valid, including whitespace.
	raw := bytes.Repeat([]byte(" "), lab.MaxBytes)
	copy(raw, "{}")
	output := commandOutput(t, "replay", "-in", writeInput(t, raw), "-format", "trace")
	if !json.Valid(output) {
		t.Fatal("did not export replayable JSON at the input byte limit")
	}
	// The first forbidden byte is a space. A bounded read followed by trimming
	// must not silently discard either the extra byte or a second document.
	raw = append(raw, ' ', '{', '}')
	var out bytes.Buffer
	if err := run([]string{"replay", "-in", writeInput(t, raw)}, &out); err == nil || out.Len() != 0 {
		t.Fatal("accepted an oversized input after trimming its truncated prefix")
	}
}

// Exercise stdin, stdout, stderr and the actual process exit status without
// changing os.Stdin globally, building a second binary, or using a shell.
func TestStdinProcess(t *testing.T) {
	if os.Getenv("QW_TEST_STDIN") == "1" {
		os.Args = []string{"queueweave", "replay", "-in", "-", "-format", "trace"}
		main()
		os.Exit(0)
	}
	for _, valid := range []bool{true, false} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStdinProcess$")
		cmd.Env = append(os.Environ(), "QW_TEST_STDIN=1")
		body := `[{"id":"request","tenant":"chat","cost":1,"service_ms":15,"first_ms":3}]`
		if !valid {
			body += " []"
		}
		cmd.Stdin = strings.NewReader(body)
		var out, diag bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &diag
		err := cmd.Run()
		cancel()
		if valid {
			var rows []sim.Request
			if err != nil || json.Unmarshal(out.Bytes(), &rows) != nil || len(rows) != 1 || rows[0].ID != "request" {
				t.Fatalf("stdin round trip: %v, stdout=%q stderr=%q", err, out.String(), diag.String())
			}
		} else {
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || out.Len() != 0 || !strings.Contains(diag.String(), "queueweave:") {
				t.Fatalf("bad input: %v, stdout=%q stderr=%q", err, out.String(), diag.String())
			}
		}
	}
}
