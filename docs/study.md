# Comparing scheduling policies across seeds

How often does changing the dispatch order help, and which tenant pays for it? On the default burst workload, deficit round robin (DRR) improved the share of requests meeting the first-token target on **32 of 32 traces**. The overall p95 time to first token (TTFT) also rose by **784.5 ms** at the median paired difference. Both observations are true. The tenant breakdown below explains why.

## Reproduce the study

Run these commands from the repository root with Go 1.23 or later. The [study command](../cmd/study/main.go) uses the same [replay engine](replay.md) as the console. It requires no server or external data.

```sh
go test ./cmd/study ./internal/lab ./internal/sim ./internal/sched
go run ./cmd/study
go run ./cmd/study -csv > study.csv
```

The reference run uses QueueWeave 1.0.0, seeds 0 through 31, four workers, 96 waiting slots, no per-tenant cap, equal tenant weights, DRR quantum 8 and a 500 ms first-token target. Its explicit equivalent is

```sh
go run ./cmd/study -start 0 -seeds 32 -workers 4 -queue 96 -per-tenant 0 -quantum 8 -target-ms 500
```

For each scenario and seed, the [generator](../internal/lab/trace.go) creates one ordered trace. FIFO serves in arrival order, round robin (RR) rotates by job, and DRR rotates by estimated work. All three receive the same arrivals, service times and deadlines. See the [dispatch rules](scheduling.md) for how credit carries between visits.

## Results

Each row compares one policy with FIFO on the same 32 traces. The three counts refer to the share meeting the service-level objective (SLO). A positive SLO difference favors the listed policy. A positive TTFT difference means a longer wait for first output. Both differences are medians of per-seed differences.

| Scenario | Policy | Higher | Same | Lower | SLO difference (percentage points) | TTFT p95 difference (ms) |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| burst | RR | 32 | 0 | 0 | +8.43 | +549.0 |
| burst | DRR | 32 | 0 | 0 | +73.49 | +784.5 |
| steady | RR | 0 | 32 | 0 | 0.00 | 0.0 |
| steady | DRR | 0 | 32 | 0 | 0.00 | 0.0 |
| deadline | RR | 2 | 7 | 23 | -2.63 | +29.5 |
| deadline | DRR | 32 | 0 | 0 | +31.58 | -41.0 |
| skew | RR | 0 | 0 | 32 | -9.90 | +536.0 |
| skew | DRR | 3 | 2 | 27 | -4.17 | +449.5 |

### Who benefits?

**Burst.** Thirteen long batch jobs arrive before the interactive traffic. All 2,656 requests across the 32 seeds eventually complete under each policy. The breakdown combines hit counts across seeds and reports the median of the 32 tenant p95 values.

| Tenant | Arrivals | FIFO hits | DRR hits | FIFO TTFT p95 (ms) | DRR TTFT p95 (ms) |
| --- | ---: | ---: | ---: | ---: | ---: |
| Chat | 1,408 | 0 | 1,408 | 1,157.0 | 263.0 |
| Search | 672 | 0 | 672 | 1,150.5 | 280.5 |
| Batch | 576 | 241 | 129 | 1,145.5 | 2,517.0 |

DRR clears more short requests within 500 ms, raising total hits from 241 to 2,209. Batch jobs wait longer and pull up the overall tail. The aggregate hit rate alone hides that cost.

**Steady.** All 3,520 requests meet the target under each policy. The median paired p95 difference is zero. The extra scheduling logic buys little on these lightly loaded traces.

**Deadline.** Chat has a 380 ms end-to-end deadline, search 690 ms and batch 1,200 ms. Across 3,648 arrivals, DRR reduces timeouts from 1,665 to 492. Chat completions rise from 547 to 2,025 while batch completions fall from 672 to 363. Each policy's p95 now describes a different population of survivors.

**Skew.** The generator assigns a cost of two units to batch jobs that actually occupy a worker for 310 to 410 ms. DRR loses to FIFO on the hit rate in 27 of 32 seeds. Batch p95 falls from 865.0 to 200.5 ms while search p95 rises from 909.0 to 1,350.0 ms. An equal budget in estimated units can produce unequal service time.

### Change one parameter

```sh
go run ./cmd/study -queue 8
```

Reducing the waiting limit to eight changes which requests get admitted. In the deadline scenario FIFO now rejects 1,262 requests and DRR rejects 710. DRR still improves median paired SLO by 16.67 percentage points, but its p95 difference changes sign from -41.0 to +177.5 ms. Compare rejected, timed-out and completed counts alongside latency.

## Audit the numbers

The default CSV has 1,536 data rows from four scenarios, 32 seeds, three policies and four cohorts. Group rows by scenario and seed and check that their `trace_sha256` values agree. Each policy has one `all` row and separate `chat`, `search` and `batch` rows. Summing all four would count every request twice.

- Every arrival is completed, timed out or rejected. A hit requires **completion** and a first output within the target, including equality. Divide `slo_hits` by `arrivals`, including rejections and timeouts in the denominator.
- TTFT includes queue time. Within a seed, sort completed requests by TTFT and use the value at one-based rank `ceil(0.95 × completed)`. An empty cohort has a blank CSV percentile. A timeout after first output still contributes no completed-call TTFT sample.
- For each seed, subtract FIFO's value from the candidate's value before taking the median. Average the two middle differences for an even number of pairs. For TTFT, omit pairs missing either percentile. All eight comparisons above have 32 valid pairs. The printed table reports valid pair counts and brackets partial tenant sample counts.

To inspect one case down to individual requests, match the seed and scenario to a CSV row and compare its digest with the replay output.

```sh
go run ./cmd/queueweave replay -scenario burst -seed 0 -format json
```

These are deterministic simulated workloads. The seeds vary the generator's timing and cost estimates within four designed traffic patterns. Win counts do not establish statistical significance or predict results on independent production traffic. The simulation omits batching, real model inference, network delays and hardware contention. Use [streamcheck](streamcheck.md) to exercise the separate loopback transport and its cancellation behavior.
