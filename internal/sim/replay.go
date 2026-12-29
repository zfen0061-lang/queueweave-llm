package sim

import (
	"container/heap"
	"errors"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"queueweave/internal/sched"
)

const (
	maxRequests = 20_000
	maxMS       = 86_400_000
)

func validate(r Request) error {
	switch {
	case !utf8.ValidString(r.ID) || strings.TrimSpace(r.ID) == "":
		return errors.New("id must be nonblank UTF-8")
	case !utf8.ValidString(r.Tenant) || strings.TrimSpace(r.Tenant) == "":
		return errors.New("tenant must be nonblank UTF-8")
	case r.AtMS < 0 || r.AtMS > maxMS:
		return fmt.Errorf("at_ms must be in [0,%d]", maxMS)
	case r.ServiceMS < 1 || r.ServiceMS > maxMS:
		return fmt.Errorf("service_ms must be in [1,%d]", maxMS)
	case r.FirstMS < 1 || r.FirstMS > r.ServiceMS:
		return errors.New("first_ms must be in [1,service_ms]")
	case r.DeadlineMS < 0 || r.DeadlineMS > maxMS:
		return fmt.Errorf("deadline_ms must be in [0,%d]", maxMS)
	case r.Cost < 1 || r.Cost > 4096:
		return errors.New("cost must be in [1,4096]")
	}
	return nil
}

type replay struct {
	report   Report
	queue    *sched.Queue
	calendar calendar
	byID     map[string]*event
	busy     []bool
}

// Run simulates one non-preemptive policy, advancing only to state transitions.
// Completion wins a tie with a deadline. All releases and expirations precede
// dispatch to existing waiters. Tied arrivals are then admitted in trace order,
// dispatching between arrivals. Invalid input never produces a partial report.
func Run(c sched.Config, trace []Request) (Report, error) {
	n := len(trace)
	if n < 1 || n > maxRequests {
		return Report{}, fmt.Errorf("trace length must be in [1,%d]", maxRequests)
	}
	queue, err := sched.New(c)
	if err != nil {
		return Report{}, err
	}
	s := replay{
		report:   Report{Policy: c.Policy, Records: make([]Record, n)},
		queue:    queue,
		calendar: make(calendar, n),
		byID:     make(map[string]*event, n),
		busy:     make([]bool, c.Workers),
	}
	entries := make([]event, n)
	for i, r := range trace {
		if err := validate(r); err != nil {
			return Report{}, fmt.Errorf("trace[%d]: %w", i, err)
		}
		if previous := s.byID[r.ID]; previous != nil {
			return Report{}, fmt.Errorf("trace[%d]: duplicate id from trace[%d]", i, previous.row)
		}
		s.report.Records[i] = Record{Request: r, StartMS: -1, FirstAtMS: -1, Worker: -1}
		entries[i] = event{when: r.AtMS, phase: arrived, row: i, slot: i}
		s.calendar[i] = &entries[i]
		s.byID[r.ID] = &entries[i]
	}
	heap.Init(&s.calendar)
	for len(s.calendar) > 0 {
		now := s.calendar[0].when
		// Expire every waiter at this time before assigning any released slot.
		for len(s.calendar) > 0 && s.calendar[0].when == now && s.calendar[0].phase != arrived {
			e := heap.Pop(&s.calendar).(*event)
			if err := s.finish(e); err != nil {
				return Report{}, err
			}
		}
		if err := s.dispatch(now); err != nil {
			return Report{}, err
		}
		// All newly scheduled events are strictly in the future.
		for len(s.calendar) > 0 && s.calendar[0].when == now {
			e := heap.Pop(&s.calendar).(*event)
			if err := s.admit(e); err != nil {
				return Report{}, err
			}
			if err := s.dispatch(now); err != nil {
				return Report{}, err
			}
			s.report.MaxWaiting = max(s.report.MaxWaiting, s.queue.Len())
		}
	}
	return s.report, nil
}

func (s *replay) admit(e *event) error {
	r := &s.report.Records[e.row]
	err := s.queue.Push(sched.Job{ID: r.ID, Tenant: r.Tenant, Cost: r.Cost})
	switch {
	case err == nil:
		if r.DeadlineMS > 0 {
			s.calendar.schedule(e, r.AtMS+r.DeadlineMS, expired)
		}
		return nil
	case errors.Is(err, sched.ErrFull):
		r.Status = "rejected"
	case errors.Is(err, sched.ErrTenantFull):
		r.Status = "tenant_full"
	default:
		return fmt.Errorf("trace[%d]: %w", e.row, err)
	}
	r.EndMS = r.AtMS
	return nil
}

func (s *replay) finish(e *event) error {
	r := &s.report.Records[e.row]
	r.EndMS = e.when
	if e.phase == completed {
		r.Status = "done"
	} else {
		r.Status = "timeout"
	}
	if r.Worker >= 0 {
		s.busy[r.Worker] = false
	} else if !s.queue.Remove(r.ID) {
		return fmt.Errorf("trace[%d]: missing expired waiter", e.row)
	}
	return nil
}

func (s *replay) dispatch(now int) error {
	// Workers are bounded to 128. A scan gives a stable, lowest-ID tie break.
	for worker, busy := range s.busy {
		if s.queue.Len() == 0 {
			break
		}
		if busy {
			continue
		}
		job, ok := s.queue.Next()
		if !ok {
			return errors.New("scheduler did not dispatch pending work")
		}
		e := s.byID[job.ID]
		r := &s.report.Records[e.row]
		r.Worker = worker
		r.StartMS = now
		s.busy[worker] = true

		// If the job cannot finish, retain its existing timeout. The first
		// token is observable only strictly before an unfinished job expires.
		if r.DeadlineMS > 0 && r.ServiceMS > e.when-now {
			if r.FirstMS < e.when-now {
				r.FirstAtMS = now + r.FirstMS
			}
			continue
		}
		if r.ServiceMS > math.MaxInt-now {
			return fmt.Errorf("trace[%d]: absolute time overflows int", e.row)
		}
		r.FirstAtMS = now + r.FirstMS
		s.calendar.schedule(e, now+r.ServiceMS, completed)
	}
	return nil
}
