# Public arrivals, simulated service

A short trace can expose a policy failure hidden by synthetic traffic. This experiment asks whether a class-level estimate of output length changes the result, then checks an explicit service requirement on a later window.

![The validation window in the local lab](https://github.com/zfen0061-lang/queueweave-llm/blob/main/docs/validation.png)

## Reproduce

Run at the project root. No download or credentials are required.

```sh
go run ./cmd/study -azure
go run ./cmd/study -azure -workers 12
go run ./cmd/study -azure -csv > azure-results.csv
go run ./cmd/study -decision
go run ./cmd/queueweave replay -in examples/validation.json -format json > later.json
```

The checked-in files include the [capacity sweep](https://github.com/zfen0061-lang/queueweave-llm/blob/main/evidence/azure.txt), [cohort CSV](https://github.com/zfen0061-lang/queueweave-llm/blob/main/evidence/azure.csv), [frozen decision](https://github.com/zfen0061-lang/queueweave-llm/blob/main/evidence/decision.txt) and [selection rule](https://github.com/zfen0061-lang/queueweave-llm/blob/main/docs/decision-plan.md). In the browser, select **Replay 3,921 public arrivals**. Change the chat weight to 1 to inspect the equal-weight alternative. Reset restores the synthetic burst.

## Data lineage

Microsoft's [Azure LLM inference trace 2023](https://github.com/Azure/AzurePublicDataset/blob/77ed9f007086c68a9780a2091a1259523fef508d/AzureLLMInferenceDataset2023.md), [CC BY 4.0](https://creativecommons.org/licenses/by/4.0/), records invocation timestamps, context token counts and generated token counts. The original publication is Patel et al., [Splitwise](https://www.microsoft.com/en-us/research/publication/splitwise-efficient-generative-llm-inference-using-phase-splitting/), ISCA 2024. See the [full credit](https://github.com/zfen0061-lang/queueweave-llm/blob/main/NOTICE.md).

Both sources were read at Git commit `77ed9f007086c68a9780a2091a1259523fef508d`. Each local CSV repeats the header on line 1. The source intervals below are one-based and inclusive of both ends. Only the selected rows and header were retained. Local line endings are normalized to LF.

| Source CSV | Calibration and selection | Later block |
| --- | --- | --- |
| [Code](https://github.com/Azure/AzurePublicDataset/blob/77ed9f007086c68a9780a2091a1259523fef508d/data/AzureLLMInferenceTrace_code.csv) | [lines 3–1483](https://github.com/zfen0061-lang/queueweave-llm/blob/main/internal/arrival/data/code.csv) | [lines 1484–2918](https://github.com/zfen0061-lang/queueweave-llm/blob/main/internal/arrival/data/later-code.csv) |
| [Conversation](https://github.com/Azure/AzurePublicDataset/blob/77ed9f007086c68a9780a2091a1259523fef508d/data/AzureLLMInferenceTrace_conv.csv) | [lines 273–3256](https://github.com/zfen0061-lang/queueweave-llm/blob/main/internal/arrival/data/conv.csv) | [lines 3257–5742](https://github.com/zfen0061-lang/queueweave-llm/blob/main/internal/arrival/data/later-conv.csv) |

We use the timestamps printed in the CSV files, without inferring a real-world time zone. The date prefix is 2023-11-16. Window endpoints in the following table are exclusive. The start was set to the next full second after the later of the two files' first timestamps. No quiet seconds were removed.

| Purpose | Start | End | Code | Chat | Total |
| --- | --- | --- | ---: | ---: | ---: |
| Estimate lengths | 18:17:04 | 18:19:04 | 62 | 619 | 681 |
| Choose a policy | 18:19:04 | 18:27:04 | 1,419 | 2,365 | 3,784 |
| Check it later | 18:27:04 | 18:35:04 | 1,435 | 2,486 | 3,921 |

The [adapter](https://github.com/zfen0061-lang/queueweave-llm/blob/main/internal/arrival/arrival.go) aligns the two service classes on the same recorded clock. It orders records at source precision, breaking exact ties with code first, then floors the offset from that block's start to milliseconds. The two class labels are proxies for tenants. Actual customer identities and production queue state are unknown.

## Model assumptions

For context length `L`, recorded output length `G` and a forecast `E`, the service model uses the following integer formulas. Constants are hypothetical and independent of the Microsoft measurements.

```text
p          = 12 + ceil(L / 64)
first_ms   = p + 8
service_ms = p + 8 * G
cost       = ceil((p + 8 * E) / 10)
```

The simulator uses `G` to determine when service ends. Only `cost` enters DRR. No deadline is set. The scheduler does not preempt, batch tokens, emulate a KV cache, or model GPU contention. A different time model can change the conclusion.

| Scenario | How the cost forecast is formed |
| --- | --- |
| `azure` | Nearest-rank median of the first two minutes for each class. Code 13, chat 217 |
| `azure-pooled` | One calibration median of 183 for both classes |
| `azure-oracle` | Actual future output length for each job. A hindsight diagnostic with no online interpretation |
| `azure-later` | Next eight-minute window with the original 13 and 217 estimates. No refitting |

The first three scenarios have the same timestamps, jobs and service lengths. The recorded trace fingerprints differ because they include the cost field. FIFO and RR ignore that field. A [test](https://github.com/zfen0061-lang/queueweave-llm/blob/main/cmd/study/azure_test.go) verifies that their outcome summaries agree across estimators.

## Sensitivity to capacity

All comparisons below use equal DRR weights, a waiting cap of 96, quantum 8, the per-class estimate and a 500 ms target. The hit rate counts all 3,784 arrivals in the selection window. A request must receive its first output within the target and ultimately finish.

| Slots | FIFO hit rate | DRR hit rate | FIFO rejections | DRR rejections | FIFO p95 ms | DRR p95 ms |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 4 | 0.16% | 6.03% | 2,640 | 2,491 | 52,443 | 62,611 |
| 8 | 0.74% | 15.75% | 1,476 | 1,216 | 25,757 | 31,545 |
| 12 | 33.11% | 47.12% | 318 | 25 | 7,522 | 14,228 |
| 16 | 72.49% | 80.05% | 3 | 0 | 2,994 | 1,751 |
| 24 | 100.00% | 100.00% | 0 | 0 | 110 | 109 |

At 12 slots, the DRR hit rate is 40.94% with a pooled estimate and 42.10% with knowledge of the actual output length. Better cost prediction does not directly optimize the hit count. DRR allocates estimated work. The evaluation rewards completed requests clearing a latency threshold.

## Checking the selected weight

Equal weights cost chat 216 hits in the selection block while adding 746 code hits. After this observation we defined the [selection rule](https://github.com/zfen0061-lang/queueweave-llm/blob/main/docs/decision-plan.md) before scoring the later block. It protects chat hits relative to FIFO, then maximizes overall hits. The selected chat weight is 24, the largest value in the tested grid. The experiment makes no global optimality claim.

| Policy in the later block | Chat hits | Code hits | Overall hits / 3,921 | Rejections | Completion-only p95 ms |
| --- | ---: | ---: | ---: | ---: | ---: |
| FIFO | 1,037 | 150 | 1,187 | 183 | 4,215 |
| Equal weights | 888 | 821 | 1,709 | 109 | 6,862 |
| Chat 24, code 1 | 1,500 | 144 | 1,644 | 291 | 9,019 |

The chosen policy passed the stated count constraint. It still lost six code hits, added 108 rejections and increased the completed-only p95 by 4,804 ms relative to FIFO. Cohorts of completions also changed. There is no basis for generalizing from one adjacent time block to deployment. A new constraint on rejections, latency or code service should be tested on a fresh, unused time block.

[Run the experiment](https://github.com/zfen0061-lang/queueweave-llm/blob/main/cmd/study/decision.go) · [Inspect the raw decision report](https://github.com/zfen0061-lang/queueweave-llm/blob/main/evidence/decision.txt) · [Return to the overview](https://github.com/zfen0061-lang/queueweave-llm/blob/main/README.md)
