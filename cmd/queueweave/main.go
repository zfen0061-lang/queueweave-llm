// QueueWeave is a local experiment notebook, CLI and synthetic SSE service.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"queueweave/internal/desk"
	"queueweave/internal/gateway"
	"queueweave/internal/lab"
)

const help = `QueueWeave · multi-tenant scheduling lab
  queueweave                   open the local console on a free loopback port
  queueweave serve             run HTTP, /v1/stream and /api/replay on :8787
  queueweave replay            compare FIFO, RR and DRR on the same trace
  queueweave version           print the engine version
  queueweave <command> -h      show command flags

No account or model needed. Use -in timings.csv to replay completed calls.
The Azure 2023 sample (Microsoft AzurePublicDataset, CC BY 4.0) uses
public arrivals and token counts. See docs/azure.md for attribution.`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "queueweave:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return serve([]string{"-port", "0", "-open"}, out)
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprintln(out, help)
		return nil
	case "version", "--version":
		fmt.Fprintln(out, lab.Version)
		return nil
	case "replay":
		return replay(args[1:], out)
	case "serve":
		return serve(args[1:], out)
	default:
		return fmt.Errorf("unknown command %q; run queueweave help", args[0])
	}
}

func common(f *flag.FlagSet, c *lab.Config) {
	f.IntVar(&c.Workers, "workers", c.Workers, "concurrent slots (1..128)")
	f.IntVar(&c.Queue, "queue", c.Queue, "maximum waiting jobs (1..100000)")
	f.IntVar(&c.PerTenant, "per-tenant", c.PerTenant, "per-tenant waiting cap, 0 = off")
	f.IntVar(&c.Quantum, "quantum", c.Quantum, "DRR quantum (1..4096)")
}
func replay(args []string, out io.Writer) error {
	c := lab.Default()
	f := flag.NewFlagSet("replay", flag.ContinueOnError)
	common(f, &c)
	input := f.String("in", "", "configuration or trace JSON (use - for stdin), or a .csv file of completed requests")
	format := f.String("format", "table", "table, json, config or trace")
	f.StringVar(&c.Scenario, "scenario", c.Scenario, "burst, steady, deadline, skew, azure, azure-pooled, azure-oracle or azure-later")
	f.IntVar(&c.Seed, "seed", c.Seed, "non-negative preset seed")
	f.IntVar(&c.TargetMS, "target-ms", c.TargetMS, "first-token target for completed calls")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional argument")
	}
	if *input != "" {
		csv := strings.EqualFold(filepath.Ext(*input), ".csv")
		options := false
		f.Visit(func(v *flag.Flag) {
			if v.Name != "in" && v.Name != "format" && (!csv || v.Name == "seed" || v.Name == "scenario") {
				options = true
			}
		})
		if options {
			if csv {
				return errors.New("a CSV workload cannot be combined with -seed or -scenario")
			}
			return errors.New("put the tuning flags in the input configuration when using -in")
		}
		file := os.Stdin
		if *input != "-" {
			var err error
			file, err = os.Open(*input)
			if err != nil {
				return err
			}
			defer file.Close()
		}
		data, e := io.ReadAll(io.LimitReader(file, lab.MaxBytes+1))
		if e != nil {
			return e
		}
		if len(data) > lab.MaxBytes {
			return errors.New("input exceeds 6 MiB")
		}
		if csv {
			var imported lab.Config
			imported, e = lab.ParseCSV(data)
			c.Scenario, c.Trace = imported.Scenario, imported.Trace
		} else {
			c, e = lab.Parse(data)
		}
		if e != nil {
			return e
		}
	}
	book, err := lab.Compare(c)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	switch *format {
	case "json":
		return enc.Encode(book)
	case "config", "trace":
		var value any = book.Trace
		if *format == "config" {
			value = book.Frozen()
		}
		buf := new(bytes.Buffer)
		writer := json.NewEncoder(buf)
		writer.SetEscapeHTML(false)
		if err := writer.Encode(value); err != nil {
			return err
		}
		if buf.Len() > lab.MaxBytes {
			return errors.New("export exceeds the 6 MiB replay limit; split the input")
		}
		_, err = out.Write(buf.Bytes())
		return err
	case "table":
		fmt.Fprintln(out, "Trace SHA-256:", book.Digest)
		fmt.Fprintf(out, "%d requests | %d workers | SLO: completed + first token within %d ms\n", len(book.Trace), c.Workers, c.TargetMS)
		tbl := tabwriter.NewWriter(out, 0, 1, 3, ' ', 0)
		fmt.Fprintln(tbl, "POLICY\tARRIVED\tDONE\tTIMEOUT\tREJECT\tSLO\tTTFT-P95\tMAX WAITING")
		for _, r := range book.Runs {
			m := r.Overall
			tt := "n/a"
			if m.FirstP95 != nil {
				tt = fmt.Sprint(*m.FirstP95, "ms")
			}
			fmt.Fprintf(tbl, "%s\t%d\t%d\t%d\t%d\t%.1f%%\t%s\t%d\n", r.Policy, m.Total, m.Completed, m.TimedOut, m.Rejected, 100*float64(m.SLOHits)/float64(m.Total), tt, r.MaxWaiting)
		}
		return tbl.Flush()
	default:
		return fmt.Errorf("unknown format %q", *format)
	}
}
func serve(args []string, out io.Writer) error {
	f := flag.NewFlagSet("serve", flag.ContinueOnError)
	c := lab.Default()
	common(f, &c)
	policy := f.String("policy", "drr", "live scheduler: fifo, rr or drr")
	port := f.Int("port", 8787, "port on 127.0.0.1; 0 = choose a free port")
	launch := f.Bool("open", false, "open the console in the default browser")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 || *port < 0 || *port > 65535 {
		return errors.New("expected a port between 0 and 65535, no positional arguments")
	}
	pool, err := gateway.New(c.Scheduler(*policy))
	if err != nil {
		return err
	}
	defer pool.Close()
	l, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(*port)))
	if err != nil {
		return err
	}
	defer l.Close()
	s := &http.Server{Handler: desk.New(pool), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 75 * time.Second, WriteTimeout: 80 * time.Second}
	stop, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	url := "http://" + l.Addr().String() + "/"
	fmt.Fprintf(out, "QueueWeave %s\n%s\nSynthetic streams only. Press Ctrl+C to stop.\n", lab.Version, url)
	if *launch {
		if err := openBrowser(url); err != nil {
			fmt.Fprintln(out, "Open the URL above in a browser.")
		}
	}
	ended := make(chan error, 1)
	go func() { ended <- s.Serve(l) }()
	select {
	case err := <-ended:
		return err
	case <-stop.Done():
		pool.Close()
		ctx, done := context.WithTimeout(context.Background(), 4*time.Second)
		defer done()
		if err := s.Shutdown(ctx); err != nil {
			return err
		}
		if err := <-ended; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
func openBrowser(url string) error {
	var proc *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		proc = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		proc = exec.Command("open", url)
	default:
		proc = exec.Command("xdg-open", url)
	}
	if err := proc.Start(); err != nil {
		return err
	}
	go func() { _ = proc.Wait() }()
	return nil
}
