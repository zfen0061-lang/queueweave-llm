package desk_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"queueweave/internal/desk"
	"queueweave/internal/gateway"
	"queueweave/internal/lab"
)

func call(t *testing.T, h http.Handler, method, path, origin, ctype, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "http://127.0.0.1:8787"+path, strings.NewReader(body))
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestConsoleRoutes(t *testing.T) {
	h := desk.New(http.NotFoundHandler())
	var entry []byte
	for _, tc := range []struct{ path, mime string }{
		{"/", "text/html"}, {"/index.html", "text/html"}, {"/app.js", "text/javascript"},
		{"/app.css", "text/css"}, {"/health", "application/json"},
	} {
		w := call(t, h, "GET", tc.path, "", "", "")
		if w.Code != 200 || w.Body.Len() == 0 || !strings.HasPrefix(w.Header().Get("Content-Type"), tc.mime) {
			t.Errorf("GET %s: %d, %d bytes, %q", tc.path, w.Code, w.Body.Len(), w.Header().Get("Content-Type"))
		}
		if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" ||
			!strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s missing console response headers", tc.path)
		}
		switch tc.path {
		case "/":
			entry = w.Body.Bytes()
		case "/index.html":
			if !bytes.Equal(entry, w.Body.Bytes()) {
				t.Error("console paths serve different entry pages")
			}
		case "/app.js":
			// Even an empty JS bundle has a non-empty wrapper. Verify that
			// both the replay UI and the live panel reached the HTTP client.
			for _, route := range []string{"/api/replay", "/v1/stream", "/v1/stats"} {
				if !bytes.Contains(w.Body.Bytes(), []byte(route)) {
					t.Errorf("missing %s client in the console bundle", route)
				}
			}
		case "/health":
			var health struct {
				Version string
				OK      bool
			}
			if err := json.Unmarshal(w.Body.Bytes(), &health); err != nil || !health.OK || health.Version != lab.Version {
				t.Errorf("health=%s, decode error=%v", w.Body, err)
			}
		}
	}
	for _, tc := range []struct {
		method, path string
		code         int
	}{
		{"GET", "/missing", 404}, {"GET", "/api/replay", 405}, {"POST", "/health", 405},
	} {
		if w := call(t, h, tc.method, tc.path, "", "application/json", "{}"); w.Code != tc.code {
			t.Errorf("%s %s: %d, want %d", tc.method, tc.path, w.Code, tc.code)
		}
	}
}

func TestReplayEqualsBrowserEngine(t *testing.T) {
	h := desk.New(http.NotFoundHandler())
	for _, body := range []string{
		`{"scenario":"burst","seed":85,"workers":2,"per_tenant":2,"weights":{"chat":3}}`,
		`[{"id":"r1","tenant":"请求","cost":1,"service_ms":5,"first_ms":1,"deadline_ms":5}]`,
	} {
		want, err := lab.ReplayJSON([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		w := call(t, h, "POST", "/api/replay", "http://127.0.0.1:8787", "application/json; charset=utf-8", body)
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") ||
			!bytes.Equal(w.Body.Bytes(), want) {
			t.Fatalf("HTTP replay differs from the offline engine: code %d, got %d bytes, want %d", w.Code, w.Body.Len(), len(want))
		}
	}
}

func TestRejectedPostsNeverReachStreamHandler(t *testing.T) {
	h := desk.New(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("unexpected dispatch to live workers")
	}))
	for _, tc := range []struct {
		path, origin, kind, body string
		code                     int
	}{
		{"/api/replay", "http://localhost:9001", "application/json", "{}", 403},
		{"/v1/stream", "http://localhost:9001", "application/json", "{}", 403},
		{"/v1/stream", "", "text/plain", "{}", 415},
		{"/api/replay", "", "", "{}", 415},
		{"/api/replay", "", "application/json", `{"workers":0}`, 400},
		{"/api/replay", "", "application/json", `{"target":12}`, 400},
		{"/api/replay", "", "application/json", `{} {}`, 400},
		{"/api/replay", "", "application/json", strings.Repeat(" ", lab.MaxBytes-1) + "{}", 413},
	} {
		w := call(t, h, "POST", tc.path, tc.origin, tc.kind, tc.body)
		var diag struct{ Error string }
		if w.Code != tc.code || json.Unmarshal(w.Body.Bytes(), &diag) != nil || diag.Error == "" {
			t.Errorf("%s (%d bytes): got %d, want %d and a JSON error", tc.path, len(tc.body), w.Code, tc.code)
		}
	}
}

// Use a real loopback connection to verify that the console's router preserves
// Flush support and that virtual experiments never change live counters.
func TestLiveAndVirtualIsolation(t *testing.T) {
	cfg := lab.Default()
	cfg.Workers = 1
	pool, err := gateway.New(cfg.Scheduler("rr"))
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewServer(desk.New(pool))
	t.Cleanup(s.Close)
	t.Cleanup(pool.Close)
	client := s.Client()
	client.Timeout = 10 * time.Second
	post := func(path, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest("POST", s.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", s.URL)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %s", path, resp.Status)
		}
		return resp
	}
	replay := post("/api/replay", `{"scenario":"deadline","workers":3}`)
	var report lab.Comparison
	if err := json.NewDecoder(replay.Body).Decode(&report); err != nil || len(report.Runs) != 3 || report.Config.Workers != 3 {
		t.Fatalf("replay failed: %v", err)
	}
	stream := post("/v1/stream", `{"tenant":"chat","cost":1,"tokens":2,"interval_ms":3,"timeout_ms":5000}`)
	body, err := io.ReadAll(stream.Body)
	if err != nil || !strings.HasPrefix(stream.Header.Get("Content-Type"), "text/event-stream") ||
		bytes.Count(body, []byte("event: token\n")) != 2 || !bytes.Contains(body, []byte("event: done\n")) {
		t.Fatalf("stream: %q, err=%v", body, err)
	}
	resp, err := client.Get(s.URL + "/v1/stats")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stats: %s", resp.Status)
	}
	var stats gateway.Stats
	if err := json.NewDecoder(resp.Body).Decode(&stats); err != nil {
		t.Fatal(err)
	}
	if stats.Policy != "rr" || stats.Workers != 1 || stats.Admitted != 1 || stats.Completed != 1 || stats.Waiting != 0 || stats.Active != 0 {
		t.Fatalf("unexpected live counters after replay and one stream: %+v", stats)
	}
}
