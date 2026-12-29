# Replay semantics

[The replay engine](../internal/sim/replay.go) answers a narrow question. Given the same arrivals, service durations and first-output times, which requests would each admission policy start, finish, decline or time out? It shares the [waiting queue](../internal/sched/queue.go) with the live service. It advances a virtual clock without sleeps, network calls or model execution.

## Input contract

`sim.Run(config, trace)` takes a scheduler configuration and 1–20,000 requests. It returns one record per request in the **original input order** even when arrivals are unsorted. Invalid input returns an error and an empty report. Input slices and configuration maps stay unchanged.

| JSON field | Units and range | Meaning |
| --- | --- | --- |
| `id` | Nonblank UTF-8, unique in the trace | Stable request identifier |
| `tenant` | Nonblank UTF-8 | Queue owner, matched exactly |
| `at_ms` | 0–86,400,000 | Time since trace origin |
| `cost` | 1–4,096 units | Estimated work charged to the tenant in DRR |
| `service_ms` | 1–86,400,000 | Occupancy from dispatch through successful completion |
| `first_ms` | 1 through `service_ms` | Elapsed service time to first output |
| `deadline_ms` | 0–86,400,000 | Total budget from arrival, including the wait. Zero disables the deadline |

Workers handle one request at a time. A deadline can interrupt work. Apart from expiry, a running job keeps its worker until completion. Cost affects DRR selection only. Vary it independently of service duration to test what happens with inaccurate work estimates.

## One timestamp, one order

1. Release all workers completing at this millisecond. Finishing exactly at the deadline counts as success.
2. Remove every due waiter and stop every unfinished request whose budget just expired. These requests cannot start, resume, or produce a first output at this instant.
3. Assign waiting work to all available workers in ascending worker-ID order. The scheduler chooses the job for each worker.
4. Admit this millisecond’s arrivals in input order. Dispatch immediately after each arrival, before admitting the next one.

Queue and per-tenant caps count only pending jobs. If both caps are hit, the global rejection takes precedence. `max_waiting` is the largest pending count after immediate dispatch. A request going straight to a free worker adds zero.

## A trace you can check by hand

Import this complete configuration and inspect FIFO. It sets one worker, one waiting slot and no per-tenant cap. Importing a bare array would use the defaults of four workers and 96 waiting slots.

```json
{"workers":1,"queue":1,"trace":[
  {"id":"a","tenant":"batch","at_ms":0,"cost":5,"service_ms":8,"first_ms":2,"deadline_ms":5},
  {"id":"b","tenant":"chat","at_ms":1,"cost":1,"service_ms":1,"first_ms":1,"deadline_ms":4},
  {"id":"c","tenant":"chat","at_ms":2,"cost":1,"service_ms":1,"first_ms":1,"deadline_ms":0},
  {"id":"d","tenant":"chat","at_ms":5,"cost":1,"service_ms":3,"first_ms":3,"deadline_ms":3}
]}
```

| ID | Status | Worker | Start | First output | End |
| --- | --- | ---: | ---: | ---: | ---: |
| a | timeout | 0 | 0 | 2 | 5 |
| b | timeout | −1 | −1 | −1 | 5 |
| c | rejected | −1 | −1 | −1 | 2 |
| d | done | 0 | 5 | 8 | 8 |

At 5 ms, **a** has already emitted an output, **b** expires in the queue, and **d** immediately takes the freed worker. Its first output and completion both land exactly on its deadline, so both count. If **d** instead needed 4 ms of service with the same 3 ms first-output delay and budget, it would time out at 8 with no observed first output.

## Reading a record

The fields `start_ms`, `first_at_ms` and `end_ms` are absolute offsets from trace origin. Workers are zero-based. The sentinel `-1` denotes no assigned worker, no start or no observed first output. A request rejected for global capacity has status `rejected`. A request rejected for per-tenant capacity has status `tenant_full`. Both end at arrival.

- Queue delay for a started request is `start_ms - at_ms`. A timeout before dispatch spends its whole budget in the queue.
- Time to first output is `first_at_ms - at_ms` only if the first output exists. A timeout can still have a first output.
- Count rejections and timeouts alongside latency. A lower percentile can follow from dropping requests before their first output.

## Implementation and verification

An indexed min-heap orders events by time, phase and input position. Each request has at most one scheduled event. On dispatch, an earlier successful finish replaces the pending timeout in place. A job destined to time out retains only that timeout. This avoids stale completion events releasing a worker twice.

With N requests and W workers, calendar and worker bookkeeping costs O(N log N + N W) time and O(N + W) space. W is at most 128. Scheduling policy costs are additional. Very long histories can exceed a 32-bit absolute clock, in which case the engine returns an error. A 64-bit build covers the entire input range.

```sh
go test -count=1 ./internal/sim
go test -run '^$' -fuzz '^FuzzClock$' -fuzztime=10s ./internal/sim
go test -run '^$' -bench BenchmarkReplay -benchmem ./internal/sim
```

[The reference clock](../internal/sim/oracle_test.go) scans each simulated millisecond and checks the full report, including worker IDs and peak waiting depth. It shares the queue policy to isolate event timing. The standard suite exercises all 2,058 combinations of seven patterns in ordered triples, three policies and two worker counts, plus 500 seeded mixed traces. [Targeted tests](../internal/sim/replay_test.go) also pin policy differences, tie handling and capacity limits.

The benchmark measures local replay computation time. Model execution, network latency, prefill, batching and device contention are outside this simulation. Real deployment claims require separate measurements.
