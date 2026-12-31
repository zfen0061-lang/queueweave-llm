# QueueWeave LLM

**Would you trade 612 chat hits for 65 more hits overall?** Replay the same 3,921 public LLM arrivals under three scheduling policies. Service times are simulated.

[**Replay the experiment**](https://zfen0061-lang.github.io/queueweave-llm/#replay=azure-later&lang=en&workers=12&chat=24) · [Downloads](https://github.com/zfen0061-lang/queueweave-llm/releases/latest) · [中文](README.zh-CN.md) · [Evidence](docs/verification.md) · [Data](docs/azure.md)

Choose **Try chat weight 1**. Total hits rise from 1,644 to 1,709, while chat hits fall from 1,500 to 888. A hit means the first token arrived within 500 ms and the request finished. No API key, model or sign-up required.

**Share** copies a link or the result with its link. The recipient’s browser reruns the preset. File imports and settings inherited from them cannot generate links. [What goes into a link](docs/verification.md#replay-links)

**Try your own timings.** Download the [five-row CSV template](examples/timings.csv) or choose **Download timing CSV** in the lab. Select **Import JSON / CSV**. Set one worker, four waiting slots, a 65 ms target and quantum 4. FIFO completes 2 jobs and DRR completes 5. The importer subtracts the original wait and replaces tenant labels. [Column guide and limits](docs/timings.md)

For native streams, run `go run ./cmd/queueweave serve -port 0` from the source root and open the printed loopback address.

[![Comparing 3,921 public arrivals at chat weight 24 with FIFO](docs/validation.png)](https://zfen0061-lang.github.io/queueweave-llm/#replay=azure-later&lang=en&workers=12&chat=24)

## One decision, two costs

QueueWeave uses Go to compare FIFO, per-tenant round robin and weighted deficit round robin (DRR). Can we increase total hits while keeping at least as many chat hits as FIFO?

The experiment uses public Azure 2023 invocation times and token counts. A simple, explicit formula assigns simulated service durations. Two service classes act as tenants. The first two minutes calibrate cost estimates. Eight minutes select a weight. A later eight-minute block checks it without refitting.

| Later block | Chat hits | Code hits | All hits / 3,921 | Rejections | Completed TTFT p95 |
| --- | ---: | ---: | ---: | ---: | ---: |
| FIFO | 1,037 | 150 | 1,187 | 183 | 4,215 ms |
| Equal-weight DRR | 888 | 821 | 1,709 | 109 | 6,862 ms |
| Selected DRR, chat 24, code 1 | 1,500 | 144 | 1,644 | 291 | 9,019 ms |

Equal weights delivered the most hits but missed the chat constraint. The selected policy improved total hits by 457 versus FIFO, while adding 108 rejections and increasing p95 by 4,804 ms. A deployment decision would need explicit limits on those costs and new validation data. No model or GPU performance was measured. [All candidates](evidence/decision.txt)

## Reproduce locally

The application has no third-party Go dependencies. From the module root with Go 1.23 or later, run

```sh
go test ./...
go run ./cmd/queueweave replay -in examples/validation.json
go run ./cmd/queueweave replay -in examples/timings.csv -workers 1 -queue 4 -target-ms 65 -quantum 4
go run ./cmd/study -decision
go run ./cmd/study -azure
go run ./cmd/study
go run ./cmd/streamcheck
go run ./cmd/queueweave serve -port 8787
```

Follow the printed loopback address. Press Ctrl+C to stop. The local page includes live SSE streams with synthetic numbered tokens. For a standalone browser-only replay tool, build the same engine as WebAssembly and open the output file locally.

```sh
go run ./cmd/offline -out QueueWeave.html
```

Choose **EN** at the top right and **Replay 3,921 public arrivals**. The sample needs no network access. Export a replay input for another run or a full report for analysis.

## Engineering notes

* [Queue rules](docs/scheduling.md) cover indexed cancellation, credit retention, the bounded advance over unproductive DRR rounds, and comparisons against a slow reference model.
* [Replay semantics](docs/replay.md) specify event order, admission, timeouts and non-preemptive service. The same Go code powers the CLI, native HTTP API and browser.
* [Gateway](docs/gateway.md) documents the worker pool, request lifecycle and counter invariants. [Streamcheck](docs/streamcheck.md) starts its own loopback service and checks each event.
* [Synthetic study](docs/study.md) shows paired results for four workloads across 32 seeds, including the case where underpriced work defeats the policy.
* [Source credits](NOTICE.md) describe the public data and runtime. See [the recorded verification](docs/verification.md) for test scope and limits.

## Contributing

Have a counterexample? [Share a minimal synthetic trace](https://github.com/zfen0061-lang/queueweave-llm/issues/new?template=replay.md), the settings, the observed order and what you expected. Remove real prompts, customer IDs and credentials. See [the contributor guide](CONTRIBUTING.md).

The code is [MIT licensed](LICENSE). The excerpts from the Azure dataset retain [CC BY 4.0 attribution](NOTICE.md).
