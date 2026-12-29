package sched

import (
	"errors"
	"math/rand"
	"slices"
	"strconv"
	"testing"
)

// model is deliberately slow. It keeps one flat slice, scans for IDs and
// tenants, and simulates a visit at a time without skipping empty rounds.
type model struct {
	cfg     Config
	jobs    []Job
	order   []string
	balance map[string]int
	open    string
}

func (m *model) push(j Job) error {
	if j.ID == "" || j.Tenant == "" || j.Cost <= 0 || j.Cost > 4096 {
		return ErrInvalid
	}
	n := 0
	for _, existing := range m.jobs {
		if j.ID == existing.ID {
			return ErrDuplicate
		}
		if existing.Tenant == j.Tenant {
			n++
		}
	}
	if len(m.jobs) >= m.cfg.Queue {
		return ErrFull
	}
	if m.cfg.PerTenant > 0 && n >= m.cfg.PerTenant {
		return ErrTenantFull
	}
	if n == 0 {
		m.order = append(m.order, j.Tenant)
	}
	m.jobs = append(m.jobs, j)
	return nil
}

func (m *model) head(tenant string) int {
	for i, item := range m.jobs {
		if item.Tenant == tenant {
			return i
		}
	}
	return -1
}

func (m *model) remove(id string) bool {
	for i, item := range m.jobs {
		if item.ID != id {
			continue
		}
		m.jobs = slices.Delete(m.jobs, i, i+1)
		if m.head(item.Tenant) < 0 {
			m.order = slices.DeleteFunc(m.order, func(name string) bool { return name == item.Tenant })
			delete(m.balance, item.Tenant)
			if m.open == item.Tenant {
				m.open = ""
			}
		}
		return true
	}
	return false
}

// Lazy cancellation must make the same service decisions as removing every
// dead ID up front. Include partially funded visits and multi-round costs.
func TestEligibleOrderMatchesExplicitRemoval(t *testing.T) {
	for _, policy := range []string{"fifo", "rr", "drr"} {
		t.Run(policy, func(t *testing.T) {
			r := rand.New(rand.NewSource(603))
			for trial := range 100 {
				c := testConfig(policy)
				c.Weights = map[string]int{"1": 3, "2": 2}
				q, ref := newTestQueue(t, c), newTestQueue(t, c)
				var jobs []Job
				for i := range 36 {
					cost := 1 + r.Intn(8)
					if trial%5 == 0 {
						cost = 4096 - i
					}
					j := Job{strconv.Itoa(i), strconv.Itoa(r.Intn(7)), cost}
					push(t, q, j)
					push(t, ref, j)
					jobs = append(jobs, j)
				}
				for range trial % 12 {
					q.Next()
					ref.Next()
				}
				dead := make(map[string]bool)
				for _, j := range jobs {
					if (trial%10 == 0 || r.Intn(2) == 0) && ref.Remove(j.ID) {
						dead[j.ID] = true
					}
				}
				for {
					got, ok := q.NextEligible(func(j Job) bool { return !dead[j.ID] })
					want, present := ref.Next()
					if got != want || ok != present {
						t.Fatalf("trial %d: got (%+v,%v), want (%+v,%v)", trial, got, ok, want, present)
					}
					if !ok {
						break
					}
				}
				if q.Len() != 0 || len(q.lanes) != 0 || q.visiting {
					t.Fatal("canceled jobs left live scheduler state")
				}
			}
		})
	}
}

func (m *model) rotate() {
	front := m.order[0]
	copy(m.order, m.order[1:])
	m.order[len(m.order)-1] = front
	m.open = ""
}

func (m *model) next() (Job, bool) {
	if len(m.jobs) == 0 {
		return Job{}, false
	}
	if m.cfg.Policy == "fifo" {
		j := m.jobs[0]
		m.remove(j.ID)
		return j, true
	}
	// Every tenant gets a positive grant and costs are bounded.
	for i := 0; i <= 4097*len(m.order); i++ {
		tenant := m.order[0]
		job := m.jobs[m.head(tenant)]
		if m.cfg.Policy == "drr" {
			if m.open != tenant {
				m.balance[tenant] += m.cfg.Quantum * max(1, m.cfg.Weights[tenant])
				m.open = tenant
			}
			if m.balance[tenant] < job.Cost {
				m.rotate()
				continue
			}
			m.balance[tenant] -= job.Cost
		}
		m.remove(job.ID)
		head := m.head(tenant)
		if head >= 0 && (m.cfg.Policy == "rr" || m.balance[tenant] < m.jobs[head].Cost) {
			m.rotate()
		}
		return job, true
	}
	panic("reference stalled")
}

// Check both observable behavior and the link/index invariants needed
// for a later cancellation. Index corruption can otherwise stay latent.
func checkState(t *testing.T, step int, q *Queue, m *model) {
	t.Helper()
	if q.Len() != len(m.jobs) || len(q.lanes) != len(m.order) {
		t.Fatalf("step %d: size mismatch", step)
	}
	for _, want := range m.jobs {
		node := q.pending[want.ID]
		if node == nil || node.Value.(Job) != want {
			t.Fatalf("step %d: index mismatch for %+v", step, want)
		}
	}
	if q.cfg.Policy == "fifo" {
		if q.active.Len() != 0 || q.fifo.Len() != len(m.jobs) {
			t.Fatalf("step %d: bad FIFO sizes", step)
		}
		j := 0
		for e := q.fifo.Front(); e != nil; e = e.Next() {
			if q.pending[m.jobs[j].ID] != e {
				t.Fatalf("step %d: FIFO link %d", step, j)
			}
			j++
		}
		return
	}
	if q.active.Len() != len(m.order) || q.fifo.Len() != 0 || q.visiting != (m.open != "") {
		t.Fatalf("step %d: visit/active mismatch", step)
	}
	i := 0
	for e := q.active.Front(); e != nil; e = e.Next() {
		name := m.order[i]
		l := e.Value.(*lane)
		if q.lanes[name] != l || l.active != e || l.count == 0 || l.count != l.waiting.Len() || l.credit != m.balance[name] {
			t.Fatalf("step %d: tenant or credit mismatch for %s", step, name)
		}
		elem := l.waiting.Front()
		for _, item := range m.jobs {
			if item.Tenant == name {
				if elem != q.pending[item.ID] {
					t.Fatalf("step %d: broken queue link for %+v", step, item)
				}
				elem = elem.Next()
			}
		}
		if elem != nil {
			t.Fatalf("step %d: excess lane entries", step)
		}
		i++
	}
}

func exercise(t *testing.T, c Config, input []byte) {
	t.Helper()
	q := newTestQueue(t, c)
	m := &model{cfg: c, balance: make(map[string]int)}
	compareNext := func(step int) {
		got, ok := q.Next()
		want, present := m.next()
		if got != want || ok != present {
			t.Fatalf("step %d: Next()=(%+v,%t), want (%+v,%t)", step, got, ok, want, present)
		}
	}
	step := 0
	for len(input) >= 4 {
		id := strconv.Itoa(int(input[1]) % 29)
		switch input[0] % 10 {
		case 0, 1, 2:
			compareNext(step)
		case 3, 4:
			if q.Remove(id) != m.remove(id) {
				t.Fatalf("step %d: Remove(%s) mismatch", step, id)
			}
		default:
			j := Job{id, string(rune('a' + input[2]%7)), int(input[3])%61 + 1}
			got, want := q.Push(j), m.push(j)
			if !errors.Is(got, want) {
				t.Fatalf("step %d: Push(%+v)=%v, want %v", step, j, got, want)
			}
		}
		checkState(t, step, q, m)
		input = input[4:]
		step++
	}
	for remaining := len(m.jobs); remaining >= 0; remaining-- {
		compareNext(step)
		checkState(t, step, q, m)
		step++
	}
}

func TestQueuesAgainstModel(t *testing.T) {
	input := make([]byte, 4*5000)
	rng := rand.New(rand.NewSource(270711))
	_, _ = rng.Read(input)
	for _, policy := range []string{"fifo", "rr", "drr"} {
		t.Run(policy, func(t *testing.T) {
			c := testConfig(policy)
			c.Weights = map[string]int{"b": 3, "d": 64, "g": 2}
			c.Queue = 16
			c.PerTenant = 4
			exercise(t, c, input)
		})
	}
}

func FuzzWaitingQueue(f *testing.F) {
	f.Add(byte(2), byte(1), byte(4), []byte{5, 0, 2, 60, 5, 1, 1, 47, 5, 2, 1, 1, 2, 0, 0, 0, 3, 2, 0, 0})
	f.Add(byte(1), byte(4), byte(0), []byte{6, 2, 1, 4, 5, 3, 1, 2, 5, 1, 2, 7, 4, 3, 1, 2})
	f.Add(byte(0), byte(16), byte(1), []byte{6, 2, 1, 4, 5, 3, 1, 2, 9, 5, 2, 4})
	f.Fuzz(func(t *testing.T, p, quantum, cap byte, actions []byte) {
		c := testConfig([]string{"fifo", "rr", "drr"}[p%3])
		c.Queue = 16
		c.Quantum = int(quantum%32) + 1
		c.PerTenant = int(cap) % 7
		c.Weights = map[string]int{"a": 4, "f": 2}
		exercise(t, c, actions[:min(1024, len(actions))])
	})
}
