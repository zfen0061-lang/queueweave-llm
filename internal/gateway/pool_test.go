package gateway

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// A handler whose socket cannot progress must not hold the scheduling lock
// or keep a worker after its request is canceled.
type slowWriter struct {
	*httptest.ResponseRecorder
	writing chan struct{}
	unblock chan struct{}
	once    sync.Once
}

func (w *slowWriter) Write([]byte) (int, error) {
	w.once.Do(func() { close(w.writing) })
	<-w.unblock
	return 0, io.ErrClosedPipe
}

func TestBlockedWriteReleasesWorkerOnCancellation(t *testing.T) {
	g := makeGateway(t, config())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &slowWriter{ResponseRecorder: httptest.NewRecorder(), writing: make(chan struct{}), unblock: make(chan struct{})}
	release := sync.OnceFunc(func() { close(w.unblock) })
	defer release()
	done := make(chan struct{})
	go func() {
		defer close(done)
		body := strings.Replace(quick, `"tokens":2`, `"tokens":256`, 1)
		g.ServeHTTP(w, httptest.NewRequest("POST", "/v1/stream", strings.NewReader(body)).WithContext(ctx))
	}()
	select {
	case <-w.writing:
	case <-time.After(3 * time.Second):
		t.Fatal("handler never tried to write")
	}
	cancel()
	waitFor(t, g, func(s Stats) bool { return s.Active == 0 && s.Canceled == 1 })
	if r := local(context.Background(), g, quick); !strings.Contains(r.Body.String(), "event: done") {
		t.Fatal("blocked writer prevented independent work")
	}
	// Closing the pool itself must not wait for socket I/O.
	ended := make(chan struct{})
	go func() { g.Close(); close(ended) }()
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Fatal("pool shutdown waited on the writer")
	}
	release()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not return")
	}
	assertBalance(t, g.Stats())
}

type orderedWriter struct {
	*httptest.ResponseRecorder
	name  string
	began chan<- string
}

func (w *orderedWriter) WriteHeader(code int) {
	w.ResponseRecorder.WriteHeader(code)
	w.began <- w.name
}

func TestLiveServiceFollowsPolicy(t *testing.T) {
	for _, tc := range []struct {
		policy string
		want   []string
	}{
		{"fifo", []string{"a1", "a2", "b1"}},
		{"rr", []string{"a1", "b1", "a2"}},
		{"drr", []string{"b1", "a1", "a2"}},
	} {
		t.Run(tc.policy, func(t *testing.T) {
			c := config()
			c.Policy, c.Queue, c.PerTenant = tc.policy, 3, 0
			g := makeGateway(t, c)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var wg sync.WaitGroup
			wg.Add(1)
			go func() { defer wg.Done(); local(ctx, g, hold) }()
			waitFor(t, g, func(s Stats) bool { return s.Active == 1 })
			began := make(chan string, 3)
			for i, job := range []struct {
				name, tenant string
				cost         int
			}{{"a1", "a", 4}, {"a2", "a", 2}, {"b1", "b", 2}} {
				body := fmt.Sprintf(`{"tenant":%q,"cost":%d,"tokens":1,"interval_ms":1,"timeout_ms":5000}`, job.tenant, job.cost)
				w := &orderedWriter{ResponseRecorder: httptest.NewRecorder(), name: job.name, began: began}
				wg.Add(1)
				go func() {
					defer wg.Done()
					g.ServeHTTP(w, httptest.NewRequest("POST", "/v1/stream", strings.NewReader(body)))
				}()
				waitFor(t, g, func(s Stats) bool { return s.Waiting == i+1 })
			}
			cancel()
			wg.Wait()
			close(began)
			var order []string
			for id := range began {
				order = append(order, id)
			}
			if !slices.Equal(order, tc.want) {
				t.Fatalf("service starts %v; expected %v", order, tc.want)
			}
			s := g.Stats()
			assertBalance(t, s)
			if s.Completed != 3 || s.Canceled != 1 {
				t.Fatalf("unexpected final counters %+v", s)
			}
		})
	}
}

func TestConservationUnderContention(t *testing.T) {
	const clients = 24
	const overflow = 48
	c := config()
	c.Workers, c.Queue, c.PerTenant = 4, clients, 0
	g := makeGateway(t, c)
	blocker, unblock := context.WithCancel(context.Background())
	defer unblock()
	var wg sync.WaitGroup
	for i := 0; i < c.Workers; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); local(blocker, g, hold) }()
	}
	waitFor(t, g, func(s Stats) bool { return s.Active == c.Workers })
	half, drop := context.WithCancel(context.Background())
	defer drop()
	for i := 0; i < clients; i++ {
		ctx := context.Background()
		if i%2 == 0 {
			ctx = half
		}
		body := strings.Replace(quick, "chat", fmt.Sprintf("tenant-%d", i%5), 1)
		wg.Add(1)
		go func() { defer wg.Done(); local(ctx, g, body) }()
	}
	waitFor(t, g, func(s Stats) bool { return s.Waiting == c.Queue })
	rejected := make(chan int, overflow)
	for i := 0; i < overflow; i++ {
		go func() { rejected <- local(context.Background(), g, quick).Code }()
	}
	for i := 0; i < overflow; i++ {
		if code := <-rejected; code != http.StatusTooManyRequests {
			t.Fatalf("full queue admitted %d", code)
		}
		assertBalance(t, g.Stats())
	}
	drop()
	waitFor(t, g, func(s Stats) bool { return s.Waiting == clients/2 && s.Canceled == clients/2 })
	unblock()
	wg.Wait()
	s := g.Stats()
	assertBalance(t, s)
	if s.Completed != clients/2 || s.Canceled != clients/2+uint64(c.Workers) || s.Rejected != overflow || s.Active+s.Waiting != 0 {
		t.Fatalf("unexpected final counters %+v", s)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.live) != 0 || g.queue.Len() != 0 {
		t.Fatal("session registry not drained")
	}
}

func TestCloseRacesAdmission(t *testing.T) {
	c := config()
	c.Workers, c.Queue, c.PerTenant = 3, 8, 0
	g := makeGateway(t, c)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if r := local(ctx, g, quick); r.Code != http.StatusGatewayTimeout || g.Stats().Admitted != 0 {
		t.Fatal("expired request reached the scheduler")
	}

	// Force one active job, then release submitters and shutdown together.
	// Individual admission outcomes depend on lock order. Quiescence does not.
	const clients = 40
	replies := make(chan *httptest.ResponseRecorder, clients+1)
	go func() { replies <- local(context.Background(), g, hold) }()
	waitFor(t, g, func(s Stats) bool { return s.Active == 1 })
	start := make(chan struct{})
	for i := 0; i < clients; i++ {
		go func() {
			<-start
			replies <- local(context.Background(), g, hold)
		}()
	}
	closed := make(chan struct{})
	go func() { <-start; g.Close(); close(closed) }()
	close(start)
	timer := time.NewTimer(4 * time.Second)
	defer timer.Stop()
	for i := 0; i <= clients; i++ {
		select {
		case r := <-replies:
			switch r.Code {
			case http.StatusOK:
				if !strings.Contains(r.Body.String(), "event: shutdown") {
					t.Fatalf("missing terminal event: %s", r.Body)
				}
			case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			default:
				t.Fatalf("unexpected response %d: %s", r.Code, r.Body)
			}
		case <-timer.C:
			t.Fatal("a submitter did not return after shutdown")
		}
	}
	select {
	case <-closed:
	case <-timer.C:
		t.Fatal("pool did not drain")
	}
	s := g.Stats()
	assertBalance(t, s)
	if !s.Closed || s.Active+s.Waiting != 0 || s.Admitted != s.Canceled || s.Canceled == 0 {
		t.Fatalf("shutdown left a live request: %+v", s)
	}
}

// Submit without an HTTP handler, leaving cancellation cleanup deliberately
// unscheduled. A worker stays busy on its unbuffered handoff until canceled.
func submitWithoutHandler(t *testing.T, g *Gateway, tenant string, budget time.Duration) *stream {
	t.Helper()
	ctx, stop := context.WithCancelCause(context.Background())
	t.Cleanup(func() { stop(nil) })
	now := time.Now()
	s := &stream{
		req: request{Tenant: tenant, Cost: 4, Tokens: 1, IntervalMS: 1},
		ctx: ctx, stop: stop, queued: now, deadline: now.Add(budget),
		ready: make(chan struct{}), done: make(chan struct{}), next: make(chan int),
	}
	if err := g.admit(s); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCanceledHeadKeepsTenantTurn(t *testing.T) {
	for _, policy := range []string{"fifo", "rr", "drr"} {
		t.Run(policy, func(t *testing.T) {
			c := config()
			c.Policy, c.Queue, c.PerTenant, c.Quantum = policy, 3, 0, 4
			g := makeGateway(t, c)
			blocker := submitWithoutHandler(t, g, "busy", time.Hour)
			old := submitWithoutHandler(t, g, "a", time.Hour)
			want := submitWithoutHandler(t, g, "a", time.Hour)
			submitWithoutHandler(t, g, "b", time.Hour)
			old.stop(context.Canceled)
			blocker.stop(context.Canceled)
			waitFor(t, g, func(s Stats) bool {
				return s.Active == 1 && s.Waiting == 1 && s.Canceled == 2
			})
			select {
			case <-want.ready:
			default:
				t.Fatal("canceling tenant a's head spent its turn")
			}
			g.await(old) // Late cleanup must not count the same stream twice.
			if got := g.Stats(); got.Canceled != 2 || got.Admitted != 4 {
				t.Fatalf("cancellation totals %+v", got)
			}
		})
	}
}

func TestExpiredWaiterDoesNotBlockAdmission(t *testing.T) {
	for _, limit := range []string{"global", "tenant"} {
		t.Run(limit, func(t *testing.T) {
			c := config()
			if limit == "global" {
				c.PerTenant = 0
			} else {
				c.Queue = 3
			}
			g := makeGateway(t, c)
			submitWithoutHandler(t, g, "busy", time.Hour)
			submitWithoutHandler(t, g, "live", time.Hour)
			expired := submitWithoutHandler(t, g, "a", 100*time.Millisecond)
			time.Sleep(time.Until(expired.deadline))
			submitWithoutHandler(t, g, "a", time.Hour)
			select {
			case <-expired.done:
				if expired.result != context.DeadlineExceeded {
					t.Fatal(expired.result)
				}
			default:
				t.Fatal("expired waiter was not released")
			}
			s := g.Stats()
			assertBalance(t, s)
			if s.Rejected != 0 || s.TimedOut != 1 || s.Waiting != 2 || s.Active != 1 {
				t.Fatalf("unexpected counters %+v", s)
			}
		})
	}
}

func TestExpiredLaneCannotPassEarlierTenantOnReentry(t *testing.T) {
	c := config()
	c.Queue, c.PerTenant = 4, 0
	g := makeGateway(t, c)
	blocker := submitWithoutHandler(t, g, "busy", time.Hour)
	expired := submitWithoutHandler(t, g, "a", 100*time.Millisecond)
	live := submitWithoutHandler(t, g, "b", time.Hour)
	time.Sleep(time.Until(expired.deadline))
	// Tenant a is now inactive. Its next job must join behind tenant b,
	// even with free queue slots and no handler awake to remove the old ID.
	submitWithoutHandler(t, g, "a", time.Hour)
	blocker.stop(context.Canceled)
	waitFor(t, g, func(s Stats) bool {
		return s.Active == 1 && s.Waiting == 1 && s.TimedOut == 1
	})
	select {
	case <-live.ready:
	default:
		t.Fatal("returning tenant inherited its expired lane position")
	}
}
