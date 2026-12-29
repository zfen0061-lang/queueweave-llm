// Package sched orders pending work. A caller must serialize all queue access.
package sched

import (
	"container/list"
	"errors"
	"fmt"
	"maps"
)

const maxCost = 4096

var (
	ErrFull       = errors.New("waiting queue full")
	ErrTenantFull = errors.New("tenant waiting queue full")
	ErrDuplicate  = errors.New("duplicate pending job ID")
	ErrInvalid    = errors.New("invalid scheduler input")
)

// Job carries an estimate in the same units as Config.Quantum.
type Job struct {
	ID     string `json:"id"`
	Tenant string `json:"tenant"`
	Cost   int    `json:"cost"`
}

// Config controls admission and dispatch. Workers are managed by the caller.
type Config struct {
	Policy    string         `json:"policy"`
	Workers   int            `json:"workers"`
	Queue     int            `json:"queue"`
	PerTenant int            `json:"per_tenant"`
	Quantum   int            `json:"quantum"`
	Weights   map[string]int `json:"weights"`
}

// Validate checks every field, including those dormant under the current policy.
func (c Config) Validate() error {
	switch {
	case c.Policy != "fifo" && c.Policy != "rr" && c.Policy != "drr":
		return fmt.Errorf("%w: policy must be fifo, rr or drr", ErrInvalid)
	case c.Workers < 1 || c.Workers > 128:
		return fmt.Errorf("%w: workers must be in [1,128]", ErrInvalid)
	case c.Queue < 1 || c.Queue > 100000:
		return fmt.Errorf("%w: queue must be in [1,100000]", ErrInvalid)
	case c.PerTenant < 0 || c.PerTenant > 100000:
		return fmt.Errorf("%w: per_tenant must be in [0,100000]", ErrInvalid)
	case c.Quantum < 1 || c.Quantum > maxCost:
		return fmt.Errorf("%w: quantum must be in [1,4096]", ErrInvalid)
	}
	for name, weight := range c.Weights {
		if name == "" || weight < 1 || weight > 64 {
			return fmt.Errorf("%w: weights require nonempty names and values in [1,64]", ErrInvalid)
		}
	}
	return nil
}

type lane struct {
	waiting list.List // Job, used by rr and drr
	active  *list.Element
	count   int // pending jobs, including those stored in the shared FIFO
	grant   int
	credit  int
}

// Queue is a single-owner waiting queue. Construct it with New and do not copy it.
type Queue struct {
	cfg      Config
	pending  map[string]*list.Element
	lanes    map[string]*lane
	fifo     list.List // Job
	active   list.List // *lane, in visit order
	visiting bool      // front lane has received its DRR grant for this visit
}

// New snapshots configuration, including weights for currently inactive tenants.
func New(c Config) (*Queue, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	c.Weights = maps.Clone(c.Weights)
	return &Queue{cfg: c, pending: make(map[string]*list.Element), lanes: make(map[string]*lane)}, nil
}

// Len counts waiting jobs only. Next immediately frees the returned job's ID and slot.
func (q *Queue) Len() int { return len(q.pending) }

// Push enqueues a job without dispatching it. Checks run in the order
// invalid input, duplicate ID, global capacity, then per-tenant capacity.
func (q *Queue) Push(j Job) error {
	if j.ID == "" || j.Tenant == "" || j.Cost < 1 || j.Cost > maxCost {
		return fmt.Errorf("%w: nonempty ID and tenant and cost in [1,4096] required", ErrInvalid)
	}
	if q.pending[j.ID] != nil {
		return ErrDuplicate
	}
	if q.Len() == q.cfg.Queue {
		return ErrFull
	}
	l := q.lanes[j.Tenant]
	if l != nil && q.cfg.PerTenant > 0 && l.count >= q.cfg.PerTenant {
		return ErrTenantFull
	}
	if l == nil {
		l = &lane{grant: q.cfg.Quantum * max(q.cfg.Weights[j.Tenant], 1)}
		q.lanes[j.Tenant] = l
		if q.cfg.Policy != "fifo" {
			l.active = q.active.PushBack(l)
		}
	}
	l.count++
	if q.cfg.Policy == "fifo" {
		q.pending[j.ID] = q.fifo.PushBack(j)
	} else {
		q.pending[j.ID] = l.waiting.PushBack(j)
	}
	return nil
}

// Remove cancels a pending job without charging its tenant or rotating its lane.
func (q *Queue) Remove(id string) bool {
	e := q.pending[id]
	if e == nil {
		return false
	}
	q.unlink(e)
	return true
}

func (q *Queue) unlink(e *list.Element) Job {
	j := e.Value.(Job)
	delete(q.pending, j.ID)
	l := q.lanes[j.Tenant]
	l.count--
	if q.cfg.Policy == "fifo" {
		q.fifo.Remove(e)
	} else {
		l.waiting.Remove(e)
	}
	if l.count == 0 {
		if l.active != nil {
			if l.active == q.active.Front() {
				q.visiting = false
			}
			q.active.Remove(l.active)
		}
		delete(q.lanes, j.Tenant)
	}
	return j
}

// Next dispatches one job. It never waits for a worker or returns false with work pending.
func (q *Queue) Next() (Job, bool) {
	return q.NextEligible(nil)
}

// NextEligible is Next with lazy cancellation. It discards ineligible heads
// before considering their cost or rotating the lane. The callback must not
// call back into the queue. It may see a live head more than once.
func (q *Queue) NextEligible(keep func(Job) bool) (Job, bool) {
	if q.Len() == 0 {
		return Job{}, false
	}
	if q.cfg.Policy == "fifo" {
		for q.fifo.Len() > 0 {
			j := q.unlink(q.fifo.Front())
			if keep == nil || keep(j) {
				return j, true
			}
		}
		return Job{}, false
	}
	if q.cfg.Policy == "drr" {
		q.fundHead(keep)
	} else if keep != nil {
		for q.active.Len() > 0 {
			if q.cleanHead(q.active.Front().Value.(*lane), keep) {
				break
			}
		}
	}
	if q.active.Len() == 0 {
		return Job{}, false
	}
	l := q.active.Front().Value.(*lane)
	j := q.unlink(l.waiting.Front())
	if l.waiting.Len() != 0 {
		if q.cfg.Policy == "drr" {
			l.credit -= j.Cost
			// A canceled, expensive successor must not end an open visit.
			if keep != nil && !q.cleanHead(l, keep) {
				return j, true
			}
		}
		if q.cfg.Policy == "rr" || l.credit < l.waiting.Front().Value.(Job).Cost {
			q.active.MoveToBack(l.active)
			q.visiting = false
		}
	}
	return j, true
}

func (q *Queue) cleanHead(l *lane, keep func(Job) bool) bool {
	for e := l.waiting.Front(); e != nil; e = l.waiting.Front() {
		if keep(e.Value.(Job)) {
			return true
		}
		q.unlink(e)
	}
	return false
}

// fundHead runs at most two scans. If no head fits on the first scan,
// skip exactly the complete rounds in which *no* tenant would be served.
// This avoids thousands of empty rotations when costs dwarf the quantum.
func (q *Queue) fundHead(keep func(Job) bool) {
	n := q.active.Len()
	skip := maxCost
	for i := 0; i < 2*n; i++ {
		if i == n && q.active.Len() == 0 {
			return
		}
		if i == n && skip > 0 {
			for e := q.active.Front(); e != nil; e = e.Next() {
				l := e.Value.(*lane)
				l.credit += skip * l.grant
			}
		}
		l := q.active.Front().Value.(*lane)
		// Visit each original lane once, including lanes emptied here.
		// The bulk advance and second scan use those same eligible heads.
		if i < n && keep != nil && !q.cleanHead(l, keep) {
			continue
		}
		if !q.visiting {
			l.credit += l.grant
		}
		missing := l.waiting.Front().Value.(Job).Cost - l.credit
		if missing <= 0 {
			q.visiting = true
			return
		}
		skip = min(skip, (missing-1)/l.grant)
		q.active.MoveToBack(l.active)
		q.visiting = false
	}
	panic("sched: no payable head after bounded DRR advance")
}
