# Dispatch rules and invariants

[The scheduler](../internal/sched/queue.go) owns the waiting set. Its caller owns the clock, worker slots and the lifetime of running requests. Use one event loop or one lock to serialize all methods, including `Len`. A queue makes no network calls, reads no wall clock and takes no random samples. Given the same ordered calls and configuration, it makes the same decisions.

## Admission and cancellation

`Push` never dispatches a job. It validates the job, rejects an already pending ID, checks the global waiting cap and then checks the tenant's waiting cap. Rejection leaves the queue unchanged. Use `errors.Is` with `ErrInvalid`, `ErrDuplicate`, `ErrFull` and `ErrTenantFull`. If both caps are full, the global limit wins. `Remove` returns true exactly once per pending ID. A canceled job pays no service cost.

`Next` removes the selected ID and frees the waiting slot immediately. Limit checks exclude requests already assigned to workers. A caller that needs IDs to stay unique for longer must enforce that property separately. When a tenant's last job leaves, its balance and position expire. A returning tenant joins the tail.

| Field | Domain | Scope |
| --- | --- | --- |
| policy | fifo, rr, drr | All jobs on the queue |
| workers | 1–128 | Enforced by the caller |
| queue | 1–100,000 | Total pending jobs |
| per_tenant | 0–100,000 | Zero disables the tenant cap |
| quantum | 1–4,096 | Cost units per visit at weight 1 |
| weights | Named tenants with integer weights 1–64 | Defaults to 1 for each omitted tenant |
| job ID, tenant | Nonempty strings | ID is global within the waiting set |
| cost | 1–4,096 | Estimate in the same units as quantum |

The constructor validates all fields even for policies that ignore weights or costs. It copies the weight map. Callers may safely change their own map after construction. String canonicalization, request body limits and identity checks belong to the caller.

## Worked example

A sends jobs A1–A4 with estimated costs 1, 2, 2 and 3. Then B sends B1–B3 costing 4 each. All arrive before the first dispatch. With equal weights and a quantum of 4, the schedules are as follows.

| Policy | Dispatch sequence | Unit of service |
| --- | --- | --- |
| fifo | A1 A2 A3 A4 B1 B2 B3 | One global queue |
| rr | A1 B1 A2 B2 A3 B3 A4 | One job per active tenant per visit |
| drr | A1 A2 B1 A3 A4 B2 B3 | One weighted cost grant per visit, with carry-over |

For DRR, A spends three credits on its first visit. A3 needs two credits, so A keeps its remaining one and moves to the tail. A receives four more on the next visit, enough to cover A3 and A4. A visit can span multiple calls to `Next`. The caller never has to allocate a whole batch of workers to one tenant.

The active list records tenant arrival order. Each tenant keeps its own FIFO. A tenant with a large head job cannot bypass it with smaller jobs arriving later. An open DRR visit ends on exhaustion, or immediately after dispatch if the next head will not fit. Canceling the head of an open visit can expose a more expensive job. The next dispatch checks that job against the balance that remains.

## Bounded work when estimates are large

After a full unsuccessful round, each nonempty tenant has a positive shortfall `d = head.cost - credit` and a positive grant `g = quantum * weight`. The tenant needs `ceil(d / g)` more visits to afford its head. The number of whole future rounds in which no tenant can dispatch is the smallest `floor((d - 1) / g)` among tenants. Credit every tenant for exactly those empty rounds, preserve list order, and resume the usual scan. At least one head will fit within the next traversal. An exact multiple of the grant must leave the last visit for the ordered scan, which explains the subtraction by one.

With 100,000 heads costing 4,096 and unit grants, the first scan gives each one credit. A single bulk update adds 4,094 credits per tenant. The first tenant then gets one credit and dispatches. This avoids walking the entire ring 4,094 extra times.

| Operation | Expected work, assuming bounded IDs |
| --- | --- |
| Push, remove, FIFO or RR dispatch | O(1) on average with hash lookups |
| DRR dispatch | O(T) worst case over T active tenants, at most two eligibility scans and one bulk credit pass |
| Resident state | O(N + T + W) for N pending jobs, T active lanes and W configured weights, plus map capacity retained at high water |

The active and pending lists use Go's [container/list](https://pkg.go.dev/container/list). An ID index points to each pending element, so a cancellation does not rebuild a slice. Dispatch decisions never depend on the order of a Go map traversal.

## What the policy can and cannot guarantee

Positive grants and bounded costs let persistent tenants earn enough credit even when other tenants remain busy, provided dispatch keeps advancing. With multiple workers, actual wall time and completion order also depend on running requests. A nonpreemptive dispatcher cannot reclaim a busy slot from a long-running job. Overestimated or underestimated costs change the allocation of actual work. Admission can still reject a tenant before DRR sees it. Compare per-tenant wait and rejection rates alongside throughput.

This request-level adaptation is based on Shreedhar and Varghese's [Efficient Fair Queuing Using Deficit Round-Robin](https://web.stanford.edu/class/ee384x/EE384X/papers/DRR.pdf). The bulk credit calculation and caller-controlled cancellation semantics above describe this implementation.

## Verification

Run from the project root with Go 1.23 or newer.

```sh
go test ./internal/sched -count=1 -cover
go test ./internal/sched -run TestQueuesAgainstModel -count=10
go test ./internal/sched -run '^$' -fuzz '^FuzzWaitingQueue$' -fuzztime 30s
go test ./internal/sched -run '^$' -bench . -benchmem
```

[Model tests](../internal/sched/model_test.go) replay 5,000 seeded operations under each policy and then drain both queues. The reference uses a flat slice, linear scans and a visit-by-visit loop. Each step checks returned jobs, admission decisions, indexed links, balances and lane order. Fuzzing varies the trace, policy and limits. [Focused tests](../internal/sched/queue_test.go) exercise maximum-cost backlogs, weighted visits, cancellation and configuration ownership. The [microbenchmarks](../internal/sched/bench_test.go) keep 4,096 pending jobs across 64 tenants. Their units are one dispatch or cancellation plus readmission, excluding HTTP, worker execution and token generation.
