package sched

import (
	"strconv"
	"testing"
)

// The population and job values stay constant. Each timed iteration
// includes one dispatch and one readmission of the same ID.
func BenchmarkDispatchAndReadmit(b *testing.B) {
	for _, policy := range []string{"fifo", "rr", "drr"} {
		b.Run(policy, func(b *testing.B) {
			c := testConfig(policy)
			c.Queue = 4096
			c.Quantum = 16
			q := newTestQueue(b, c)
			for i := 0; i < c.Queue; i++ {
				push(b, q, Job{strconv.Itoa(i), strconv.Itoa(i % 64), i%31 + 1})
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				job, ok := q.Next()
				if !ok {
					b.Fatal("empty queue")
				}
				if err := q.Push(job); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkCancelAndReadmit(b *testing.B) {
	c := testConfig("drr")
	c.Queue = 4096
	q := newTestQueue(b, c)
	jobs := make([]Job, c.Queue)
	for i := range jobs {
		jobs[i] = Job{strconv.Itoa(i), strconv.Itoa(i % 64), i%31 + 1}
		push(b, q, jobs[i])
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		job := jobs[(i*251)&4095]
		if !q.Remove(job.ID) {
			b.Fatal("missing job")
		}
		if err := q.Push(job); err != nil {
			b.Fatal(err)
		}
	}
}
