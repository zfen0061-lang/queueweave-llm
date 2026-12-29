package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"queueweave/internal/sched"
)

type request struct {
	Tenant                              string
	Cost, Tokens, IntervalMS, TimeoutMS int
}

type progress struct {
	ID        string `json:"id"`
	Tenant    string `json:"tenant"`
	QueueMS   int64  `json:"queue_ms"`
	ElapsedMS int64  `json:"elapsed_ms"`
}

type tokenFrame struct {
	progress
	Index int    `json:"index"`
	Text  string `json:"text"`
}

type terminalFrame struct {
	progress
	Tokens int `json:"tokens"`
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.URL.Path {
	case "/v1/stats":
		if r.Method != http.MethodGet {
			wrongMethod(w, http.MethodGet)
			return
		}
		jsonResponse(w, http.StatusOK, g.Stats())
	case "/v1/stream":
		if r.Method != http.MethodPost {
			wrongMethod(w, http.MethodPost)
			return
		}
		g.serveStream(w, r)
	default:
		fail(w, http.StatusNotFound, "not_found", "unknown gateway path")
	}
}

func wrongMethod(w http.ResponseWriter, allow string) {
	w.Header().Set("Allow", allow)
	fail(w, http.StatusMethodNotAllowed, "method_not_allowed", "use "+allow)
}

func jsonResponse(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, code, message string) {
	jsonResponse(w, status, struct {
		Code    string `json:"error"`
		Message string `json:"message"`
	}{code, message})
}

func (g *Gateway) serveStream(w http.ResponseWriter, r *http.Request) {
	if header := r.Header.Get("Content-Type"); header != "" {
		mt, _, err := mime.ParseMediaType(header)
		if err != nil || mt != "application/json" {
			fail(w, http.StatusUnsupportedMediaType, "content_type", "expected application/json")
			return
		}
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			fail(w, http.StatusRequestEntityTooLarge, "too_large", "body must not exceed 4096 bytes")
		} else {
			fail(w, http.StatusBadRequest, "invalid_request", "could not read body")
		}
		return
	}
	input, err := decode(raw)
	if err != nil {
		fail(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	start := time.Now()
	until := start.Add(time.Duration(input.TimeoutMS) * time.Millisecond)
	ctx, cancel := context.WithDeadline(r.Context(), until)
	defer cancel()
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	s := &stream{req: input, ctx: ctx, stop: stop, queued: start, deadline: until,
		ready: make(chan struct{}), done: make(chan struct{}), next: make(chan int)}
	if err := g.admit(s); err != nil {
		writeAdmissionError(w, err)
		return
	}
	g.await(s)
	w.Header().Set("X-QueueWeave-ID", s.id)
	if s.started.IsZero() {
		writeAdmissionError(w, s.result)
		return
	}
	s.serveEvents(w)
}

func writeAdmissionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, sched.ErrFull), errors.Is(err, sched.ErrTenantFull):
		w.Header().Set("Retry-After", "1")
		code := "queue_full"
		if errors.Is(err, sched.ErrTenantFull) {
			code = "tenant_full"
		}
		fail(w, http.StatusTooManyRequests, code, err.Error())
	case errors.Is(err, errClosed):
		fail(w, http.StatusServiceUnavailable, "shutdown", "gateway closed")
	case errors.Is(err, context.DeadlineExceeded):
		fail(w, http.StatusGatewayTimeout, "queue_timeout", "deadline reached before service")
	case errors.Is(err, context.Canceled):
		// No peer is listening.
	default:
		fail(w, http.StatusInternalServerError, "internal", "unexpected admission error")
	}
}

func (s *stream) serveEvents(w http.ResponseWriter) {
	ctl := http.NewResponseController(w)
	// Bound a blocked socket separately from the scheduler's work deadline.
	// Leave time for writing a terminal timeout event on healthy connections.
	if ctl.SetWriteDeadline(s.deadline.Add(time.Second)) == nil {
		defer ctl.SetWriteDeadline(time.Time{})
	}
	queueMS := s.started.Sub(s.queued).Milliseconds()
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("X-Accel-Buffering", "no")
	w.Header().Set("X-QueueWeave-Wait-Ms", strconv.FormatInt(queueMS, 10))
	w.WriteHeader(http.StatusOK)
	if err := ctl.Flush(); err != nil {
		s.stop(err)
		<-s.done
		return
	}
	// Measure on the single writer: the worker can finish in the gap between
	// handing off the last token and this handler serializing its frame.
	info := func() progress {
		return progress{ID: s.id, Tenant: s.req.Tenant, QueueMS: queueMS, ElapsedMS: time.Since(s.queued).Milliseconds()}
	}
	sent := 0
	for {
		select {
		case i := <-s.next:
			token := tokenFrame{info(), i, "tok-" + strconv.Itoa(i)}
			if err := writeEvent(w, ctl, "token", token); err != nil {
				s.stop(err)
				<-s.done
				return
			}
			sent = i
		case <-s.done:
			name := "done"
			switch {
			case errors.Is(s.result, context.DeadlineExceeded):
				name = "timeout"
			case errors.Is(s.result, errClosed):
				name = "shutdown"
			case s.result != nil:
				return
			}
			_ = writeEvent(w, ctl, name, terminalFrame{info(), sent})
			return
		}
	}
}

func writeEvent(w http.ResponseWriter, ctl *http.ResponseController, event string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data); err != nil {
		return err
	}
	return ctl.Flush()
}

// Parse keys explicitly. DisallowUnknownFields alone accepts case variants
// and duplicate keys, which can silently change scheduling input.
func decode(data []byte) (request, error) {
	var in request
	invalid := errors.New("expected one JSON object with five distinct fields")
	if !utf8.Valid(data) {
		return in, invalid
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return in, invalid
	}
	fields := map[string]any{
		"tenant": &in.Tenant, "cost": &in.Cost, "tokens": &in.Tokens,
		"interval_ms": &in.IntervalMS, "timeout_ms": &in.TimeoutMS,
	}
	for d.More() {
		tok, err := d.Token()
		if err != nil {
			return in, invalid
		}
		k, ok := tok.(string)
		if !ok || fields[k] == nil {
			return in, invalid
		}
		if err := d.Decode(fields[k]); err != nil {
			return in, fmt.Errorf("invalid %s", k)
		}
		delete(fields, k)
	}
	if _, err := d.Token(); err != nil || len(fields) > 0 {
		return in, invalid
	}
	if _, err := d.Token(); err != io.EOF {
		return in, invalid
	}
	switch {
	case len(in.Tenant) < 1 || len(in.Tenant) > 64 || strings.TrimSpace(in.Tenant) != in.Tenant ||
		strings.IndexFunc(in.Tenant, unicode.IsControl) >= 0:
		return in, errors.New("tenant requires 1..64 UTF-8 bytes, no controls or surrounding whitespace")
	case in.Cost < 1 || in.Cost > 4096:
		return in, errors.New("cost must be in [1,4096]")
	case in.Tokens < 1 || in.Tokens > 256:
		return in, errors.New("tokens must be in [1,256]")
	case in.IntervalMS < 1 || in.IntervalMS > 500:
		return in, errors.New("interval_ms must be in [1,500]")
	case in.TimeoutMS < 1 || in.TimeoutMS > 60000:
		return in, errors.New("timeout_ms must be in [1,60000]")
	}
	return in, nil
}
