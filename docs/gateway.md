# Live streaming gateway

The [HTTP endpoint](../internal/gateway/http.go) runs a real pool of Go workers against a synthetic load. Each worker emits numbered strings on a timer. No prompt, model, key, GPU or upstream API is involved. Use this mode for client disconnects, concurrency and backpressure. Use [deterministic replay](replay.md) to compare the same exact arrivals across policies.

## Run a stream

From the repository root, run `go run ./cmd/queueweave serve`. Use another terminal for these commands. For a server already started on a random port, replace the example origin with the printed address.

```sh
curl -N -H 'Content-Type: application/json' \
  --data '{"tenant":"chat","cost":16,"tokens":6,"interval_ms":30,"timeout_ms":3000}' \
  http://127.0.0.1:8787/v1/stream

curl http://127.0.0.1:8787/v1/stats
```

PowerShell can pipe a single-quoted JSON string to curl.

```powershell
'{"tenant":"chat","cost":16,"tokens":6,"interval_ms":30,"timeout_ms":3000}' |
  curl.exe -N -H 'Content-Type: application/json' --data-binary '@-' http://127.0.0.1:8787/v1/stream

Invoke-RestMethod -Uri 'http://127.0.0.1:8787/v1/stats'
```

For a mid-stream timeout, use `tokens=50`, `interval_ms=100` and `timeout_ms=650` with a free worker. The exact count depends on the machine. Run again with `timeout_ms=15000`, interrupt curl and inspect the counters after the server sees the disconnect.

## POST /v1/stream

Send `Content-Type: application/json`. The body must contain one UTF-8 JSON object up to 4,096 bytes. All five keys are required, case-sensitive and unique. Unknown keys and trailing values fail validation. The gateway assigns an ID to each admitted request.

| Field | Value | Effect |
| --- | --- | --- |
| `tenant` | 1–64 UTF-8 bytes, no control characters or surrounding whitespace | Exact lane key |
| `cost` | integer 1–4,096 | Scheduler's estimate for deficit round robin |
| `tokens` | integer 1–256 | Number of synthetic token events requested |
| `interval_ms` | integer 1–500 | Delay before the first token and between subsequent handoffs |
| `timeout_ms` | integer 1–60,000 | Total wall-clock budget for admission, waiting and token generation after input validation |

The estimate and service time vary independently. This lets you explore what happens when a requester underestimates cost. Client-supplied tenants and costs are trusted lab inputs. Never use them as authenticated identities or enforced billing information.

### Stream

A worker assignment results in HTTP 200 and `Content-Type: text/event-stream; charset=utf-8`. Headers include `X-QueueWeave-ID` and `X-QueueWeave-Wait-Ms`. Measure time to first token at the first **token event**. The HTTP headers flush before generation begins.

Illustrative response for two tokens. A blank line separates events.

```text
event: token
data: {"id":"s-1","tenant":"chat","queue_ms":3,"elapsed_ms":34,"index":1,"text":"tok-1"}

event: token
data: {"id":"s-1","tenant":"chat","queue_ms":3,"elapsed_ms":65,"index":2,"text":"tok-2"}

event: done
data: {"id":"s-1","tenant":"chat","queue_ms":3,"elapsed_ms":65,"tokens":2}

```

Each frame includes request ID, tenant, whole milliseconds to dispatch and whole milliseconds from validated submission to serialization. Token indices start at 1. A reachable client normally receives one terminal frame.

| Terminal event | Meaning of `tokens` |
| --- | --- |
| `done` | All requested tokens reached the HTTP handler |
| `timeout` | Generation exceeded its budget after dispatch. Zero is possible before the first token |
| `shutdown` | The gateway closed during generation. Count includes prior token frames |

After headers have been flushed, the terminal event carries the outcome. A disconnected client or failed writer may not receive a terminal frame.

### Before the stream starts

The gateway error shape is `{"error":"queue_full","message":"waiting queue full"}`. The embedding server may reject a malformed HTTP request before routing it to the gateway.

| HTTP status | Gateway code | Cause |
| --- | --- | --- |
| 400 | `invalid_request` | Invalid JSON, fields, ranges or unreadable body |
| 404, 405 | `not_found`, `method_not_allowed` | Unknown gateway path or wrong method |
| 413, 415 | `too_large`, `content_type` | Oversized request or unsupported media type |
| 429 | `queue_full`, `tenant_full` | Global or per-tenant waiting limit reached. Includes a one-second Retry-After hint |
| 503 | `shutdown` | Closing gateway or canceled waiter during shutdown |
| 504 | `queue_timeout` | The deadline arrived before assignment |
| 500 | `internal` | Unexpected admission error |

## GET /v1/stats

This example shows a gateway with two in-flight requests and one waiter.

```json
{
  "policy": "drr",
  "workers": 2,
  "capacity": 8,
  "per_tenant": 4,
  "active": 2,
  "waiting": 1,
  "admitted": 10,
  "completed": 5,
  "rejected": 3,
  "canceled": 1,
  "timed_out": 1,
  "closed": false
}
```

Capacity and per-tenant limits apply to **waiting** jobs. A zero per-tenant limit disables that extra bound. A snapshot is taken under the same lock as each state change. Counters are process-local and survive repeated reads. Each admitted job belongs to exactly one bucket.

```text
admitted = active + waiting + completed + canceled + timed_out
```

- `completed` means the final token was handed to the HTTP handler. Receipt by a remote application cannot be inferred from a successful write.
- `canceled` includes admitted client cancellations, writer failures during generation and shutdown cancellations.
- `timed_out` includes admitted queue expirations and active timeouts.
- `rejected` counts only capacity denials. Malformed requests and requests that expire before admission do not affect the equation.

## Concurrency contract

The [pool](../internal/gateway/pool.go) owns one [scheduler](scheduling.md) and exactly the configured number of worker goroutines. Admission and dispatch execute under one mutex. Work assigned to a free worker immediately leaves the waiting set. The buffered work channel has one slot per worker and only carries jobs already counted as active. It cannot expand the admitted backlog.

A waiting handler removes its pending ID on cancellation. Dispatch also checks the heads it inspects before rotating a lane or charging service, so a canceled head cannot spend the tenant's turn while its handler waits for the lock. Once dispatched, the worker owns completion.

Before admission, the gateway checks a lower bound on the earliest waiting deadline. If a deadline could have passed, it sweeps the live registry once to release stale waiters. This frees capacity and ensures that a returning tenant cannot inherit the position or credit of a fully expired lane. Ordinary admissions and denials skip that scan. A client disconnect can briefly count against capacity until the handler processes it, dispatch encounters it or a deadline sweep runs.

Each token crosses an unbuffered channel into the request handler. A slow client therefore applies backpressure to subsequent generation without creating an unbounded response queue. Workers never perform socket writes and can stop even while a writer is blocked. The server's response writer must support flushing. Where write deadlines are supported, the gateway allows one extra second for delivering the terminal event.

`Close` rejects new work, cancels live jobs and joins the workers. HTTP handlers belong to the enclosing server. Call the gateway's `Close` before waiting on HTTP shutdown. A fixed worker count bounds active generation, not TCP connections, inbound body reads or the total number of HTTP handlers.

Run `go test -count=1 ./internal/gateway` to exercise disconnects through real loopback HTTP connections, simultaneous capacity denials, policy order, stalled writes and shutdown. With a compatible race detector toolchain, use `go test -race ./internal/gateway`.
