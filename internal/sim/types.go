// Package sim replays a fixed trace of synthetic requests in integer virtual time.
// It uses the same scheduler as the live gateway, without wall-clock timers.
package sim

// Request describes one logical unit of work. AtMS is relative to trace start.
// ServiceMS and FirstMS are durations measured from dispatch. DeadlineMS is
// the total time budget measured from arrival, including any time in the queue.
// A zero DeadlineMS disables the deadline. Cost influences DRR, not duration.
type Request struct {
	ID         string `json:"id"`
	Tenant     string `json:"tenant"`
	AtMS       int    `json:"at_ms"`
	Cost       int    `json:"cost"`
	ServiceMS  int    `json:"service_ms"`
	FirstMS    int    `json:"first_ms"`
	DeadlineMS int    `json:"deadline_ms"`
}

// Record contains absolute times relative to trace start. StartMS, FirstAtMS
// and Worker are -1 for milestones not reached. Worker IDs start at zero.
// Status is one of done, timeout, rejected or tenant_full.
type Record struct {
	Request
	StartMS   int    `json:"start_ms"`
	FirstAtMS int    `json:"first_at_ms"`
	EndMS     int    `json:"end_ms"`
	Status    string `json:"status"`
	Worker    int    `json:"worker"`
}

// Report retains input order. MaxWaiting excludes work dispatched immediately.
type Report struct {
	Policy     string   `json:"policy"`
	Records    []Record `json:"records"`
	MaxWaiting int      `json:"max_waiting"`
}
