// Command streamcheck drives QueueWeave over a real loopback connection.
// It accepts no URL, credentials or model input.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"queueweave/internal/gateway"
	"queueweave/internal/sched"
)

type workload struct {
	Tenant     string `json:"tenant"`
	Cost       int    `json:"cost"`
	Tokens     int    `json:"tokens"`
	IntervalMS int    `json:"interval_ms"`
	TimeoutMS  int    `json:"timeout_ms"`
}

func sample(i int) workload {
	// The fourth request has an intentionally short service budget.
	cycle := [...]workload{
		{"chat", 3, 3, 4, 5000},
		{"batch", 12, 12, 4, 5000},
		{"tools", 6, 6, 4, 5000},
		{"batch", 32, 32, 4, 64},
		{"chat", 2, 2, 4, 5000},
		{"tools", 5, 5, 4, 5000},
		{"batch", 10, 10, 4, 5000},
		{"chat", 4, 4, 4, 5000},
	}
	return cycle[i%len(cycle)]
}

type timings struct {
	Samples int      `json:"samples"`
	P50     *float64 `json:"p50"`
	P95     *float64 `json:"p95"`
}

type report struct {
	Policy          string  `json:"policy"`
	Requests        int     `json:"requests"`
	Workers         int     `json:"workers"`
	Capacity        int     `json:"queue_capacity"`
	Clients         int     `json:"clients"`
	Completed       int     `json:"completed"`
	TimedOut        int     `json:"timed_out"`
	BeforeAdmission int     `json:"pre_admission_timeouts"`
	Rejected        int     `json:"rejected"`
	Tokens          int     `json:"tokens_checked"`
	TTFT            timings `json:"ttft_ms"`
	Released        bool    `json:"released"`
}

type observation struct {
	id     string
	status string
	tokens int
	first  time.Duration
	err    error
}

func main() {
	if err := execute(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		fmt.Fprintln(os.Stderr, "streamcheck:", err)
		os.Exit(1)
	}
}

func execute(args []string, out, diag io.Writer) error {
	flags := flag.NewFlagSet("streamcheck", flag.ContinueOnError)
	flags.SetOutput(diag)
	policy := flags.String("policy", "drr", "dispatch policy (fifo, rr, drr)")
	requests := flags.Int("requests", 48, "number of loopback requests (1..4096)")
	workers := flags.Int("workers", 4, "server workers (1..128)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("unexpected positional arguments")
	}
	if *requests < 1 || *requests > 4096 {
		return errors.New("requests must be in [1,4096]")
	}
	if *workers < 1 || *workers > 128 {
		return errors.New("workers must be in [1,128]")
	}
	cfg := sched.Config{
		Policy: *policy, Workers: *workers, Queue: 4 * (*workers),
		Quantum: 4, Weights: map[string]int{"chat": 2},
	}
	r, err := run(cfg, *requests)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}

func run(cfg sched.Config, count int) (report, error) {
	g, err := gateway.New(cfg)
	if err != nil {
		return report{}, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		g.Close()
		return report{}, err
	}
	server := &httptest.Server{
		Listener: ln,
		Config: &http.Server{
			Handler: g, ReadTimeout: 5 * time.Second, IdleTimeout: 5 * time.Second,
		},
	}
	server.Start()
	defer server.Close()
	defer g.Close()

	clients := min(count, 256)
	tr := &http.Transport{MaxIdleConnsPerHost: clients}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Transport: tr, Timeout: 12 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	// Each client owns a disjoint stripe of the output. The barrier creates
	// a burst without asserting an order for the concurrent admissions.
	results := make([]observation, count)
	start := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(clients)
	for i := 0; i < clients; i++ {
		go func(first int) {
			defer wg.Done()
			<-start
			for k := first; k < count; k += clients {
				results[k] = send(client, server.URL+"/v1/stream", sample(k))
			}
		}(i)
	}
	close(start)
	wg.Wait()
	// Inspect live counters BEFORE shutdown, which could mask leaked slots.
	return reconcile(results, g.Stats(), clients)
}

func send(client *http.Client, url string, input workload) observation {
	raw, err := json.Marshal(input)
	if err != nil {
		return observation{err: err}
	}
	start := time.Now()
	resp, err := client.Post(url, "application/json", bytes.NewReader(raw))
	if err != nil {
		return observation{err: err}
	}
	defer resp.Body.Close()
	sample, err := readResponse(resp, input, start)
	sample.err = err
	return sample
}

func readResponse(resp *http.Response, input workload, start time.Time) (observation, error) {
	id := resp.Header.Get("X-QueueWeave-ID")
	if resp.StatusCode != http.StatusOK {
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if err != nil {
			return observation{}, err
		}
		var problem struct {
			Code string `json:"error"`
		}
		if err := json.Unmarshal(raw, &problem); err != nil {
			return observation{}, fmt.Errorf("HTTP %d: %w", resp.StatusCode, err)
		}
		switch {
		case resp.StatusCode == http.StatusTooManyRequests && (problem.Code == "queue_full" || problem.Code == "tenant_full") && id == "":
			return observation{status: "rejected"}, nil
		case resp.StatusCode == http.StatusGatewayTimeout && problem.Code == "queue_timeout":
			return observation{status: "timeout", id: id}, nil
		default:
			return observation{}, fmt.Errorf("unexpected HTTP %d / %s", resp.StatusCode, problem.Code)
		}
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	wait, waitErr := strconv.ParseInt(resp.Header.Get("X-QueueWeave-Wait-Ms"), 10, 64)
	if err != nil || media != "text/event-stream" || id == "" || waitErr != nil || wait < 0 {
		return observation{}, errors.New("invalid stream headers")
	}
	return readEvents(resp.Body, input, id, wait, start)
}

type frame struct {
	ID      string `json:"id"`
	Tenant  string `json:"tenant"`
	Index   int    `json:"index"`
	Text    string `json:"text"`
	Tokens  *int   `json:"tokens"`
	QueueMS *int64 `json:"queue_ms"`
}

// Decode the gateway's exact three-line events. A general SSE client could
// accept other field orders and multiline data that this contract excludes.
func readEvents(body io.Reader, input workload, id string, wait int64, start time.Time) (observation, error) {
	s := bufio.NewScanner(body)
	got := observation{id: id}
	for s.Scan() {
		if got.status != "" {
			return got, errors.New("trailing frame after terminal event")
		}
		name, ok := strings.CutPrefix(s.Text(), "event: ")
		if !ok || !s.Scan() {
			return got, errors.New("missing event name or data")
		}
		data, ok := strings.CutPrefix(s.Text(), "data: ")
		if !ok || !s.Scan() || s.Text() != "" {
			return got, errors.New("malformed SSE event boundary")
		}
		arrival := time.Since(start)
		var f frame
		if err := json.Unmarshal([]byte(data), &f); err != nil {
			return got, err
		}
		if f.ID != id || f.Tenant != input.Tenant || f.QueueMS == nil || *f.QueueMS != wait {
			return got, errors.New("stream identity or queue time mismatch")
		}
		switch name {
		case "token":
			if f.Index != got.tokens+1 || f.Index > input.Tokens || f.Text != "tok-"+strconv.Itoa(f.Index) || f.Tokens != nil {
				return got, fmt.Errorf("expected token %d of %d, got %d / %q", got.tokens+1, input.Tokens, f.Index, f.Text)
			}
			got.tokens++
			if got.tokens == 1 {
				got.first = arrival
			}
		case "done", "timeout":
			// Handing off the last requested token commits completion.
			complete := got.tokens == input.Tokens
			if f.Tokens == nil || *f.Tokens != got.tokens || (name == "done") != complete {
				return got, fmt.Errorf("inconsistent %s count after %d tokens", name, got.tokens)
			}
			got.status = name
		default:
			return got, fmt.Errorf("unexpected SSE event %q", name)
		}
	}
	if err := s.Err(); err != nil {
		return got, err
	}
	if got.status == "" {
		return got, errors.New("missing terminal event")
	}
	return got, nil
}

func reconcile(records []observation, s gateway.Stats, clients int) (report, error) {
	r := report{Policy: s.Policy, Requests: len(records), Workers: s.Workers, Capacity: s.Capacity, Clients: clients}
	var first []time.Duration
	ids := make(map[string]bool)
	for i, v := range records {
		if v.err != nil {
			return report{}, fmt.Errorf("request %d: %w", i+1, v.err)
		}
		if v.id != "" {
			if ids[v.id] {
				return report{}, fmt.Errorf("reused stream ID %q", v.id)
			}
			ids[v.id] = true
		}
		switch v.status {
		case "done":
			r.Completed++
		case "timeout":
			r.TimedOut++
			if v.id == "" {
				r.BeforeAdmission++
			}
		case "rejected":
			r.Rejected++
		default:
			return report{}, fmt.Errorf("request %d has no valid outcome", i+1)
		}
		r.Tokens += v.tokens
		if v.tokens > 0 {
			first = append(first, v.first)
		}
	}
	r.Released = s.Active == 0 && s.Waiting == 0 && !s.Closed
	if !r.Released || s.Canceled != 0 || uint64(len(ids)) != s.Admitted ||
		s.Admitted != s.Completed+s.TimedOut || s.Completed != uint64(r.Completed) ||
		s.TimedOut != uint64(r.TimedOut-r.BeforeAdmission) || s.Rejected != uint64(r.Rejected) ||
		s.Admitted+s.Rejected+uint64(r.BeforeAdmission) != uint64(r.Requests) {
		return report{}, fmt.Errorf("server/client accounting mismatch: stats=%+v observed=%+v", s, r)
	}
	r.TTFT = percentiles(first)
	return r, nil
}

func percentiles(values []time.Duration) timings {
	n := len(values)
	if n == 0 {
		return timings{}
	}
	slices.Sort(values)
	rank := func(p int) *float64 {
		d := values[(n*p+99)/100-1]
		ms := math.Round(float64(d)/float64(time.Microsecond)) / 1000
		return &ms
	}
	return timings{Samples: n, P50: rank(50), P95: rank(95)}
}
