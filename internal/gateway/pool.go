// Package gateway runs a bounded, local-only synthetic token service. It does
// not call a model. Use Close to stop the worker pool when the server exits.
package gateway

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"time"

	"queueweave/internal/sched"
)

var errClosed = errors.New("gateway is closed")

// Stats is a consistent point-in-time snapshot. Admitted equals the sum of
// Active, Waiting, Completed, Canceled and TimedOut.
type Stats struct {
	Policy    string `json:"policy"`
	Workers   int    `json:"workers"`
	Capacity  int    `json:"capacity"`
	PerTenant int    `json:"per_tenant"`
	Active    int    `json:"active"`
	Waiting   int    `json:"waiting"`
	Admitted  uint64 `json:"admitted"`
	Completed uint64 `json:"completed"`
	Rejected  uint64 `json:"rejected"`
	Canceled  uint64 `json:"canceled"`
	TimedOut  uint64 `json:"timed_out"`
	Closed    bool   `json:"closed"`
}

// Gateway implements http.Handler. The mutex protects the scheduler, live
// registry, counters, dispatch and closing the work channel. No network I/O
// occurs under this mutex or on a worker goroutine.
type Gateway struct {
	mu    sync.Mutex
	queue *sched.Queue
	live  map[string]*stream
	stats Stats
	work  chan *stream
	wg    sync.WaitGroup
	// A lower bound on pending deadlines. Removing a waiter can leave it
	// stale in the safe direction, causing at most one extra sweep.
	checkAfter time.Time
}

// Dispatch publishes started by closing ready. Completion publishes result
// by closing done. A pending cancellation only closes done.
type stream struct {
	req                       request
	id                        string
	ctx                       context.Context
	stop                      context.CancelCauseFunc
	queued, deadline, started time.Time
	ready                     chan struct{}
	next                      chan int
	done                      chan struct{}
	result                    error
}

// New starts a fixed worker pool. It owns its scheduler and configuration.
func New(c sched.Config) (*Gateway, error) {
	q, err := sched.New(c)
	if err != nil {
		return nil, err
	}
	g := &Gateway{
		queue: q, live: make(map[string]*stream), work: make(chan *stream, c.Workers),
		stats: Stats{Policy: c.Policy, Workers: c.Workers, Capacity: c.Queue, PerTenant: c.PerTenant},
	}
	g.wg.Add(c.Workers)
	for i := 0; i < c.Workers; i++ {
		go g.worker()
	}
	return g, nil
}

// Stats includes queued work only once and excludes malformed submissions.
func (g *Gateway) Stats() Stats {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.stats
	s.Waiting = g.queue.Len()
	return s
}

// Close cancels active and queued work and joins all workers. The HTTP
// server and connected handlers belong to the caller. Safe to call again.
func (g *Gateway) Close() {
	g.mu.Lock()
	if !g.stats.Closed {
		g.stats.Closed = true
		for _, s := range g.live {
			s.stop(errClosed)
			if g.queue.Remove(s.id) {
				g.finishLocked(s, context.Cause(s.ctx))
			}
		}
		close(g.work)
	}
	g.mu.Unlock()
	g.wg.Wait()
}

func (g *Gateway) admit(s *stream) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stats.Closed {
		return errClosed
	}
	now := time.Now()
	// A deadline may precede the context timer and the waiting handler
	// acquiring the lock. Reap before admission so expired waiters cannot
	// consume capacity or preserve a returning tenant's position or credit.
	if g.queue.Len() != 0 && !now.Before(g.checkAfter) {
		g.reapLocked(now)
		now = time.Now()
	}
	if err := s.causeAt(now); err != nil {
		return err
	}
	s.id = "s-" + strconv.FormatUint(g.stats.Admitted+1, 10)
	err := g.queue.Push(sched.Job{ID: s.id, Tenant: s.req.Tenant, Cost: s.req.Cost})
	if err != nil {
		if errors.Is(err, sched.ErrFull) || errors.Is(err, sched.ErrTenantFull) {
			g.stats.Rejected++
		}
		return err
	}
	if g.queue.Len() == 1 || s.deadline.Before(g.checkAfter) {
		g.checkAfter = s.deadline
	}
	g.live[s.id] = s
	g.stats.Admitted++
	g.dispatchLocked()
	return nil
}

func (g *Gateway) reapLocked(now time.Time) {
	g.checkAfter = time.Time{}
	for _, s := range g.live {
		if !s.started.IsZero() {
			continue
		}
		if err := s.causeAt(now); err != nil {
			g.queue.Remove(s.id)
			g.finishLocked(s, err)
		} else if g.checkAfter.IsZero() || s.deadline.Before(g.checkAfter) {
			g.checkAfter = s.deadline
		}
	}
}

// Claiming a worker before releasing the admission lock means the waiting
// budget is never consumed by work that could run immediately.
func (g *Gateway) dispatchLocked() {
	for !g.stats.Closed && g.stats.Active < g.stats.Workers {
		now := time.Now()
		job, ok := g.queue.NextEligible(func(j sched.Job) bool {
			s := g.live[j.ID]
			if err := s.causeAt(now); err != nil {
				g.finishLocked(s, err)
				return false
			}
			return true
		})
		if !ok {
			return
		}
		s := g.live[job.ID]
		s.started = now
		g.stats.Active++
		close(s.ready)
		// Each job in work is already active, so capacity is guaranteed.
		g.work <- s
	}
}

func (g *Gateway) await(s *stream) {
	select {
	case <-s.ready:
	case <-s.done:
	case <-s.ctx.Done():
		g.mu.Lock()
		// Removal wins only before dispatch. Otherwise the worker is the sole
		// owner of completion and will see this same cancellation.
		if g.queue.Remove(s.id) {
			g.finishLocked(s, context.Cause(s.ctx))
		}
		g.mu.Unlock()
		<-s.done
	}
}

func (g *Gateway) finishLocked(s *stream, cause error) {
	delete(g.live, s.id)
	s.result = cause
	switch {
	case cause == nil:
		g.stats.Completed++
	case errors.Is(cause, context.DeadlineExceeded):
		g.stats.TimedOut++
	default:
		g.stats.Canceled++
	}
	close(s.done)
}

func (g *Gateway) worker() {
	defer g.wg.Done()
	for s := range g.work {
		cause := s.generate()
		g.mu.Lock()
		g.stats.Active--
		g.finishLocked(s, cause)
		g.dispatchLocked()
		g.mu.Unlock()
	}
}

func (s *stream) causeAt(now time.Time) error {
	if err := context.Cause(s.ctx); err != nil {
		return err
	}
	// A timer callback can run later than the actual deadline.
	if !now.Before(s.deadline) {
		return context.DeadlineExceeded
	}
	return nil
}

func (s *stream) generate() error {
	delay := time.Duration(s.req.IntervalMS) * time.Millisecond
	timer := time.NewTimer(delay)
	defer timer.Stop()
	for i := 1; i <= s.req.Tokens; i++ {
		select {
		case <-s.ctx.Done():
			return context.Cause(s.ctx)
		case <-timer.C:
		}
		if err := s.causeAt(time.Now()); err != nil {
			return err
		}
		// The handler pulls one token at a time. Slow or disconnected readers
		// cannot create an unbounded output buffer or prevent pool shutdown.
		select {
		case <-s.ctx.Done():
			return context.Cause(s.ctx)
		case s.next <- i:
		}
		if i < s.req.Tokens {
			timer.Reset(delay)
		}
	}
	return nil
}
