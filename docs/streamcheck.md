# Check streaming over loopback

Run the standalone checker from the repository root. It starts a fresh instance of the project's [synthetic streaming gateway](../internal/gateway), binds an ephemeral TCP port on 127.0.0.1 and sends concurrent POST requests to `/v1/stream`. The checker uses neither external models nor API keys. It accepts no remote URL, bypasses proxies and refuses redirects. No separate server process is needed.

```sh
go run ./cmd/streamcheck
go run ./cmd/streamcheck -policy fifo -requests 12 -workers 1
go run ./cmd/streamcheck -policy rr -requests 128 -workers 8
go run ./cmd/streamcheck -policy drr -requests 128 -workers 8
go test ./cmd/streamcheck -count=1
```

| Flag | Default | Values |
| --- | --- | --- |
| -policy | drr | fifo, rr, drr |
| -requests | 48 | 1–4,096 |
| -workers | 4 | 1–128 |

A successful run emits one JSON object to stdout. The counts below come from a single Windows loopback run with the defaults. Timing, admission order and outcome counts can change on the next run.

```json
{
  "policy": "drr",
  "requests": 48,
  "workers": 4,
  "queue_capacity": 16,
  "clients": 48,
  "completed": 17,
  "timed_out": 3,
  "pre_admission_timeouts": 0,
  "rejected": 28,
  "tokens_checked": 111,
  "ttft_ms": {
    "samples": 18,
    "p50": 47.076,
    "p95": 107.022
  },
  "released": true
}
```

## Workload

A barrier releases up to 256 concurrent clients. Each client has a fixed share of the requests and sends its next request as soon as the previous response finishes. Every group of eight requests includes three chat, three batch and two tools streams. Configured costs equal planned token counts. One 32-token batch request per group has 64 ms for 128 ms of planned work, so it can exercise deadlines. All other requests get a 5 s budget. Each token delay is 4 ms.

The waiting budget is four times the worker count, with no per-tenant cap. DRR uses a quantum of 4 and gives chat weight 2. Other tenants have weight 1. A burst can fill the queue before any slot reopens. HTTP 429 is an observed rejection and the client does not retry. See [dispatch rules](scheduling.md) for the division between waiting jobs and running jobs.

## What the result proves

1. A 200 response identifies a stream in its headers. The reader verifies the gateway's three-line SSE frame format, tenant, stream ID, reported queue time, each one-based index and its token text. It rejects gaps, duplicate indices, missing terminal events, mismatched terminal counts and data after termination.
2. A completed stream delivered its full requested token count. An SSE timeout can follow a partial stream or arrive before the first token. The checker rejects a timeout after the full requested count, since the final token handoff commits completion. Waiting requests can instead receive HTTP 504. Both SSE timeouts and HTTP 504 responses count as timed out.
3. `requests = completed + timed_out + rejected`. The field `pre_admission_timeouts` is a subset of `timed_out`. It records a deadline reached before an ID was issued. Those requests do not appear in the gateway's admitted count.
4. The checker compares every terminal outcome with the gateway's counters, including unique IDs for admitted requests. Before shutdown, both active and waiting counts must reach zero, with zero unsolicited cancellations. This is the scope of `released`. It does not measure process memory or all goroutines.
5. Time to first token runs from immediately before the client's HTTP POST until it has read the first full token event, including the blank line. This includes connection setup where applicable, queueing, synthetic delay and local scheduling. A later timeout leaves the observed first token in the sample. Requests with no token are excluded. Percentiles use nearest rank, rounded to one microsecond and displayed in milliseconds. With zero samples both percentiles are null.

Invalid flags, unexpected HTTP outcomes, transport errors, malformed events and accounting mismatches produce an error on stderr and a nonzero exit code. Tests check protocol and accounting invariants without requiring a particular latency or number of rejections. Compare scheduling policies with a fixed arrival trace in the simulator. Use this command to exercise the live transport and resource lifecycle.
