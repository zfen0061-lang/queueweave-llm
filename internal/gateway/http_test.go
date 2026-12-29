package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"queueweave/internal/sched"
)

const quick = `{"tenant":"chat","tokens":2,"interval_ms":2,"cost":1,"timeout_ms":5000}`
const hold = `{"tenant":"chat","tokens":256,"interval_ms":500,"cost":4,"timeout_ms":40000}`

func config() sched.Config {
	return sched.Config{Policy: "drr", Workers: 1, Queue: 2, PerTenant: 1, Quantum: 2, Weights: map[string]int{"chat": 2}}
}

func makeGateway(t *testing.T, c sched.Config) *Gateway {
	t.Helper()
	g, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.Close)
	return g
}

func makeServer(t *testing.T, g *Gateway) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(g)
	server.Client().Timeout = 10 * time.Second
	t.Cleanup(server.Close)
	t.Cleanup(g.Close)
	return server
}

func local(ctx context.Context, g *Gateway, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/v1/stream", strings.NewReader(body)).WithContext(ctx)
	g.ServeHTTP(w, r)
	return w
}

func post(ctx context.Context, s *httptest.Server, body string) (*http.Response, error) {
	r, err := http.NewRequestWithContext(ctx, "POST", s.URL+"/v1/stream", strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	return s.Client().Do(r)
}

func open(t *testing.T, s *httptest.Server, body string) *http.Response {
	t.Helper()
	response, err := post(context.Background(), s, body)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { response.Body.Close() })
	if response.StatusCode != http.StatusOK ||
		!strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") ||
		response.Header.Get("X-QueueWeave-ID") == "" ||
		response.Header.Get("X-QueueWeave-Wait-Ms") == "" {
		t.Fatalf("unexpected response %d %v", response.StatusCode, response.Header)
	}
	return response
}

func waitFor(t *testing.T, g *Gateway, condition func(Stats) bool) Stats {
	t.Helper()
	stop := time.Now().Add(4 * time.Second)
	for {
		s := g.Stats()
		assertBalance(t, s)
		if condition(s) {
			return s
		}
		if time.Now().After(stop) {
			t.Fatalf("timed out at %+v", s)
		}
		time.Sleep(time.Millisecond)
	}
}

func assertBalance(t *testing.T, s Stats) {
	t.Helper()
	if s.Waiting < 0 || s.Waiting > s.Capacity || s.Active < 0 || s.Active > s.Workers ||
		s.Admitted != s.Completed+s.Canceled+s.TimedOut+uint64(s.Active+s.Waiting) {
		t.Fatalf("invalid snapshot %+v", s)
	}
}

type frame struct {
	Name      string
	ID        string `json:"id"`
	Tenant    string `json:"tenant"`
	Index     int    `json:"index"`
	Tokens    int    `json:"tokens"`
	Text      string `json:"text"`
	QueueMS   int64  `json:"queue_ms"`
	ElapsedMS int64  `json:"elapsed_ms"`
}

func readFrame(t *testing.T, rd *bufio.Reader) frame {
	t.Helper()
	line := func() string {
		x, err := rd.ReadString('\n')
		if err != nil {
			t.Fatalf("reading SSE: %v", err)
		}
		return strings.TrimSuffix(x, "\n")
	}
	name, data, sep := line(), line(), line()
	if !strings.HasPrefix(name, "event: ") || !strings.HasPrefix(data, "data: ") || sep != "" {
		t.Fatalf("bad SSE: %q %q %q", name, data, sep)
	}
	var out frame
	if err := json.Unmarshal([]byte(strings.TrimPrefix(data, "data: ")), &out); err != nil {
		t.Fatal(err)
	}
	out.Name = strings.TrimPrefix(name, "event: ")
	return out
}

func TestLiveStreamAndStats(t *testing.T) {
	g := makeGateway(t, config())
	srv := makeServer(t, g)
	resp := open(t, srv, quick)
	rd := bufio.NewReader(resp.Body)
	var last int64
	for i := 1; i <= 2; i++ {
		tok := readFrame(t, rd)
		if tok.Name != "token" || tok.Index != i || tok.Text != fmt.Sprintf("tok-%d", i) ||
			tok.ID != resp.Header.Get("X-QueueWeave-ID") || tok.Tenant != "chat" ||
			tok.ElapsedMS < last || tok.ElapsedMS < tok.QueueMS {
			t.Fatalf("frame %+v", tok)
		}
		last = tok.ElapsedMS
	}
	end := readFrame(t, rd)
	if end.Name != "done" || end.Tokens != 2 || end.ID != resp.Header.Get("X-QueueWeave-ID") || end.ElapsedMS < last {
		t.Fatal(end)
	}
	if _, err := rd.ReadByte(); err != io.EOF {
		t.Fatalf("extra data or error after done: %v", err)
	}
	got, err := srv.Client().Get(srv.URL + "/v1/stats")
	if err != nil {
		t.Fatal(err)
	}
	defer got.Body.Close()
	var stats Stats
	if err := json.NewDecoder(got.Body).Decode(&stats); err != nil {
		t.Fatal(err)
	}
	assertBalance(t, stats)
	if stats != g.Stats() || stats.Completed != 1 || stats.Policy != "drr" || stats.Capacity != 2 {
		t.Fatalf("unexpected stats %+v", stats)
	}
}

func TestActiveDeadlineIsSSE(t *testing.T) {
	g := makeGateway(t, config())
	srv := makeServer(t, g)
	resp := open(t, srv, `{"tenant":"chat","cost":1,"tokens":256,"interval_ms":20,"timeout_ms":300}`)
	rd := bufio.NewReader(resp.Body)
	for i := 0; i <= 256; i++ {
		got := readFrame(t, rd)
		if got.Name == "token" {
			if got.Index != i+1 {
				t.Fatal(got)
			}
			continue
		}
		if got.Name != "timeout" || got.Tokens != i || got.Tokens == 0 || got.Tokens >= 256 {
			t.Fatalf("terminal %+v after %d tokens", got, i)
		}
		stats := g.Stats()
		if stats.TimedOut != 1 || stats.Active != 0 || stats.Completed != 0 {
			t.Fatal(stats)
		}
		return
	}
	t.Fatal("timeout event missing")
}

func TestActiveTimeoutBeforeFirstToken(t *testing.T) {
	g := makeGateway(t, config())
	w := local(context.Background(), g, strings.Replace(hold, "40000", "25", 1))
	if w.Code != 200 || !w.Flushed {
		t.Fatal(w.Code, w.Flushed)
	}
	f := readFrame(t, bufio.NewReader(w.Body))
	if f.Name != "timeout" || f.Tokens != 0 {
		t.Fatalf("%+v", f)
	}
	assertBalance(t, g.Stats())
}

func TestPendingDeadlineIsHTTP504(t *testing.T) {
	g := makeGateway(t, config())
	srv := makeServer(t, g)
	_ = open(t, srv, hold)
	r, err := post(context.Background(), srv, strings.Replace(quick, "5000", "80", 1))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	raw, err := io.ReadAll(r.Body)
	if err != nil || r.StatusCode != 504 || !strings.Contains(string(raw), `"error":"queue_timeout"`) {
		t.Fatal(r.Status, err, string(raw))
	}
	s := g.Stats()
	if s.TimedOut != 1 || s.Active != 1 || s.Waiting != 0 {
		t.Fatal(s)
	}
	assertBalance(t, s)
}

func TestLimitsAndRealClientDisconnects(t *testing.T) {
	g := makeGateway(t, config())
	srv := makeServer(t, g)
	// The initial headers must flush even though a full run lasts 40 s.
	active := open(t, srv, hold)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errc := make(chan error, 1)
	go func() {
		resp, err := post(ctx, srv, quick)
		if resp != nil {
			resp.Body.Close()
		}
		errc <- err
	}()
	waitFor(t, g, func(s Stats) bool { return s.Waiting == 1 })
	assert429 := func(body, code string) {
		t.Helper()
		w := local(context.Background(), g, body)
		if w.Code != 429 || !strings.Contains(w.Body.String(), code) || w.Header().Get("Retry-After") == "" {
			t.Fatalf("expected %s, got %d: %s", code, w.Code, w.Body)
		}
	}
	assert429(quick, "tenant_full")
	other := make(chan *httptest.ResponseRecorder, 1)
	go func() { other <- local(context.Background(), g, strings.Replace(quick, "chat", "other", 1)) }()
	waitFor(t, g, func(s Stats) bool { return s.Waiting == 2 })
	assert429(strings.Replace(quick, "chat", "third", 1), "queue_full")
	cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("pending request: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pending client did not unblock")
	}
	waitFor(t, g, func(s Stats) bool { return s.Canceled == 1 && s.Waiting == 1 && s.Active == 1 })
	// Body.Close on this open HTTP/1 stream tears down the second transport.
	active.Body.Close()
	select {
	case w := <-other:
		if w.Code != 200 || !strings.Contains(w.Body.String(), "event: done") {
			t.Fatal(w.Code, w.Body)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("active slot was not recycled")
	}
	s := g.Stats()
	assertBalance(t, s)
	if s.Canceled != 2 || s.Completed != 1 || s.Rejected != 2 || s.Waiting+s.Active != 0 {
		t.Fatal(s)
	}
}

func TestConcurrentShutdown(t *testing.T) {
	g := makeGateway(t, config())
	srv := makeServer(t, g)
	active := open(t, srv, hold)
	waiting := make(chan *httptest.ResponseRecorder, 1)
	go func() { waiting <- local(context.Background(), g, quick) }()
	waitFor(t, g, func(s Stats) bool { return s.Waiting == 1 })
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); g.Close() }()
	}
	wg.Wait()
	w := <-waiting
	if w.Code != 503 || !strings.Contains(w.Body.String(), "shutdown") {
		t.Fatal(w.Code, w.Body)
	}
	data, err := io.ReadAll(active.Body)
	if err != nil || !strings.Contains(string(data), "event: shutdown") {
		t.Fatalf("stream %q: %v", data, err)
	}
	if w := local(context.Background(), g, quick); w.Code != 503 {
		t.Fatal(w.Code)
	}
	s := g.Stats()
	assertBalance(t, s)
	if s.Canceled != 2 || !s.Closed || s.Active+s.Waiting != 0 || s.Rejected != 0 {
		t.Fatal(s)
	}
}

func TestStrictRequestValidation(t *testing.T) {
	g := makeGateway(t, config())
	cases := []string{
		"", "{", "{}", "null", "[]", quick + quick, quick + " trailing",
		strings.Repeat(" ", 20) + "[]",
		`{"tenant":"a","tenant":"b","cost":1,"tokens":1,"timeout_ms":500,"interval_ms":2}`,
		`{"tenant":"a","id":"caller","cost":1,"tokens":1,"timeout_ms":500,"interval_ms":2}`,
		`{"tenant":"a","cost":null,"tokens":1,"timeout_ms":500,"interval_ms":2}`,
		`{"tenant":"a","cost":1,"tokens":1,"timeout_ms":500}`,
		strings.Replace(quick, "tenant", "TENANT", 1),
		strings.Replace(quick, `"cost":1`, `"cost":1.5`, 1),
		strings.Replace(quick, `"cost":1`, `"cost":4097`, 1),
		strings.Replace(quick, `"tokens":2`, `"tokens":257`, 1),
		strings.Replace(quick, `"tokens":2`, `"tokens":0`, 1),
		strings.Replace(quick, `"interval_ms":2`, `"interval_ms":501`, 1),
		strings.Replace(quick, `"interval_ms":2`, `"interval_ms":0`, 1),
		strings.Replace(quick, "5000", "60001", 1), strings.Replace(quick, "5000", "-1", 1),
	}
	for _, tenant := range []string{"", " ", " lead", "trail ", strings.Repeat("x", 65), `a\nline`, string([]byte{0xFF})} {
		cases = append(cases, strings.Replace(quick, "chat", tenant, 1))
	}
	for _, data := range cases {
		w := local(context.Background(), g, data)
		if w.Code != 400 || !json.Valid(w.Body.Bytes()) {
			t.Errorf("invalid input %q accepted: %d %s", data, w.Code, w.Body)
		}
	}
	if w := local(context.Background(), g, strings.Repeat(" ", 4097)); w.Code != 413 {
		t.Fatal(w.Code)
	}
	if s := g.Stats(); s.Admitted != 0 || s.Rejected != 0 {
		t.Fatal(s)
	}
	good := `{"tenant":"语音","cost":4096,"tokens":256,"timeout_ms":60000,"interval_ms":500}`
	if _, err := decode([]byte(good)); err != nil {
		t.Fatal(err)
	}
}

func TestRoutingAndNew(t *testing.T) {
	if _, err := New(sched.Config{}); err == nil {
		t.Fatal("invalid scheduler accepted")
	}
	g := makeGateway(t, config())
	for _, test := range []struct {
		method, path string
		code         int
	}{
		{"POST", "/v1/not-found", 404}, {"POST", "/v1/stats", 405}, {"GET", "/v1/stream", 405}, {"POST", "/v1/stream", 415},
	} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(test.method, test.path, strings.NewReader(quick))
		r.Header.Set("Content-Type", "text/plain")
		g.ServeHTTP(w, r)
		if w.Code != test.code || !json.Valid(w.Body.Bytes()) || (test.code == 405 && w.Header().Get("Allow") == "") {
			t.Fatalf("%s %s: %d %s", test.method, test.path, w.Code, w.Body)
		}
	}
}
