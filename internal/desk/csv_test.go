package desk_test

import (
	"bytes"
	"net/http"
	"os"
	"strings"
	"testing"

	"queueweave/internal/desk"
	"queueweave/internal/lab"
)

func TestCSVReplayRoutes(t *testing.T) {
	h := desk.New(http.NotFoundHandler())
	const csv = "tenant,arrival_ms,start_ms,first_output_ms,end_ms,details\nPrivateTeam,1000,1018,1020,1027,ignored-prompt\n"
	expected, err := lab.ReplayCSV([]byte(csv))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path, media, origin, input string
		status                     int
	}{
		{"/api/replay", "TeXt/Csv; charset=utf-8", "", csv, 200},
		{"/api/replay", "text/csv", "http://127.0.0.1:8787", csv, 200},
		{"/api/replay", "text/csv", "https://example.net", csv, 403},
		{"/api/replay", "text/csv", "", strings.Replace(csv, "1018", "101?", 1), 400},
		{"/api/replay", "text/csv", "", "{}", 400},
		{"/api/replay", "application/json", "", csv, 400},
		{"/v1/stream", "text/csv", "", csv, 415},
	} {
		w := call(t, h, "POST", tc.path, tc.origin, tc.media, tc.input)
		if w.Code != tc.status {
			t.Errorf("%s %s got %d, want %d", tc.path, tc.media, w.Code, tc.status)
		}
		if tc.status == 200 && !bytes.Equal(w.Body.Bytes(), expected) {
			t.Error("HTTP and package disagree")
		}
		if strings.Contains(w.Body.String(), "PrivateTeam") || strings.Contains(w.Body.String(), "ignored-prompt") {
			t.Error("original labels found in response")
		}
	}
}

func TestTimingTemplateMatchesRepository(t *testing.T) {
	example, err := os.ReadFile("../../examples/timings.csv")
	if err != nil {
		t.Fatal(err)
	}
	normalize := func(file []byte) string { return strings.ReplaceAll(string(file), "\r\n", "\n") }
	if !strings.Contains(normalize(desk.Asset("app.js")), strings.TrimSpace(normalize(example))) {
		t.Fatal("example differs from browser download")
	}
}

func TestCSVWidthBoundRespectsQuotedCommas(t *testing.T) {
	const header = "tenant,arrival_ms,start_ms,first_output_ms,end_ms,note\n"
	heavy := strings.Repeat(",", 260)
	if _, err := lab.ParseCSV([]byte(header + "tenant,0,1,2,3," + heavy)); err == nil || !strings.Contains(err.Error(), "256 columns") {
		t.Fatalf("wide input: %v", err)
	}
	if _, err := lab.ParseCSV([]byte(header + "ok,0,1,2,3,\"escaped \"\"sample\"\"\n" + heavy + "\"")); err != nil {
		t.Fatal(err)
	}
}
