package sim

import "container/heap"

type phase uint8

const (
	completed phase = iota
	expired
	arrived
)

// A request owns at most one calendar entry. Dispatch replaces the pending
// timeout with a completion only if the request can finish by its deadline.
// There can never be a second, stale event for a reused worker.
type event struct {
	when  int
	phase phase
	row   int
	slot  int // heap index; -1 when not scheduled
}

type calendar []*event

func (c calendar) Len() int { return len(c) }
func (c calendar) Less(i, j int) bool {
	x, y := c[i], c[j]
	if x.when != y.when {
		return x.when < y.when
	}
	if x.phase != y.phase {
		return x.phase < y.phase
	}
	return x.row < y.row
}
func (c calendar) Swap(i, j int) {
	c[i], c[j] = c[j], c[i]
	c[i].slot, c[j].slot = i, j
}
func (c *calendar) Push(x any) {
	e := x.(*event)
	e.slot = len(*c)
	*c = append(*c, e)
}
func (c *calendar) Pop() any {
	last := len(*c) - 1
	e := (*c)[last]
	(*c)[last] = nil
	*c = (*c)[:last]
	e.slot = -1
	return e
}
func (c *calendar) schedule(e *event, when int, kind phase) {
	e.when, e.phase = when, kind
	if e.slot < 0 {
		heap.Push(c, e)
	} else {
		heap.Fix(c, e.slot)
	}
}
