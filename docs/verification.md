# Verification record

QueueWeave 1.0.0 was checked locally on Windows x64 with Go 1.27.5. The module sets Go 1.23 as its minimum. The checks below concern the included implementation and inputs. They do not certify deployment readiness. No external service was benchmarked.

## Automated checks

| Check | Result and scope |
| --- | --- |
| Go test suite | [81 named top-level tests](../evidence/test-list.txt) passed across 10 native packages, excluding fuzz seed runs and nested subtests. No skipped top-level tests. |
| Code quality | `gofmt -l .` had no output. `go vet ./...` passed. |
| Concurrency | [Race detector](../evidence/race.txt) passed on all 10 native packages, with cgo and a compatible Clang toolchain. This checks the executed schedules. |
| Browser parity | For eight scenarios and four example files, the CLI, native HTTP API and WebAssembly returned equal parsed reports, including every request, counter and quantile. |
| Browser interaction | Headless Chromium checked both modes, English and Chinese, 320–1,440 px viewports, request lookup, keyboard details, zoom, exports, import round trips, malformed input, formula-like IDs and the validation preset. |
| Live UI | Two five-request batches in a fresh server ended with 4 completions, 1 cancellation, 5 timeouts and zero waiting or active. SSE timing and client arrival order can vary. |
| Evidence audit | The [independent Python check](../tests/audit_evidence.py) verifies four data extracts, reconstructs the public selection trace in Python, audits 1,671 aggregate rows and recomputes paired DRR results. |
| Regression drill | A [controlled exercise](../tests/regression_lab.py) made the expired-tenant ordering test fail in a temporary copy. The same test passed on the original. [Transcript](../evidence/isolated-regression.txt) |
| Build targets | Windows amd64 binaries were exercised. Go compiled the browser engine to js/wasm. Linux amd64 was cross-compiled, with no Linux execution claim. |

[Per-package statement coverage](../evidence/coverage.txt) was 99.1% for scheduling, 97.0% for the gateway, 96.6% for the experiment layer and 92.6% for simulation. The offline builder's unit coverage was only 26.1%. Building and opening its output is an extra integration check, outside Go's unit coverage. The Windows default-browser launcher was not invoked by the automated tests. They started the native binary with `serve -port 0` and opened the address in a separate headless browser.

## Repeat the checks

From the source root, run these commands. Race detection needs cgo and a supported C toolchain.

```sh
go vet ./...
go test -count=1 -cover ./...
go test -race -count=1 ./...
go test ./internal/gateway -run 'TestExpired|TestCanceled' -count=8
go test ./internal/sched -run '^$' -bench . -benchmem -benchtime 300ms -count 3
go run ./cmd/study -decision
go run ./cmd/streamcheck
python tests/audit_evidence.py
python tests/regression_lab.py
```

The source audit uses Python 3.10+ and its standard library. The optional browser check uses Python Playwright and Chromium. If Playwright already has Chromium available, omit `--chrome`. For an installed browser, replace the sample path.

```sh
go build -trimpath -buildvcs=false -o QueueWeave.exe ./cmd/queueweave
go run ./cmd/offline -out QueueWeave.html
python tests/browser_smoke.py QueueWeave.exe QueueWeave.html --chrome "C:/Program Files/Google/Chrome/Application/chrome.exe"
```

For additional short fuzz runs, run each package separately. Native fuzzing was used for parser input, independently of the JS bridge checks.

```sh
go test ./internal/lab -run '^$' -fuzz '^FuzzParse$' -fuzztime 15s
go test ./internal/sched -run '^$' -fuzz '^FuzzWaitingQueue$' -fuzztime 15s
go test ./internal/sim -run '^$' -fuzz '^FuzzClock$' -fuzztime 15s
```

## Interpreting measurements

[Queue microbenchmarks](../evidence/queue-bench.txt) keep 4,096 pending items across 64 tenants, with 4 Go processors in this run. Each iteration removes and readmits one job. Three DRR dispatch/readmit samples measured 235.2, 200.8 and 171.0 ns/op, each at 96 B and 2 allocations per operation. This kernel omits locks, sockets, inference, and end-to-end waiting. Do not convert it to a claim of HTTP throughput.

[One streamcheck observation](../evidence/streamcheck.json) used 48 clients, four slots and 16 waiting positions. It recorded 17 completions, three timeouts and 28 rejections. The checker verified 117 token frames and found no remaining active or waiting work. Its observed first-token times include partial streams. [Metric definitions](streamcheck.md) explain why these values differ from virtual-time results. A run recorded elsewhere in the documentation can have different event counts.

The implementation handles in-process scheduling. It has no durable queue, distributed coordination, authentication, upstream model, token-level preemption or continuous batching. The service listens only on loopback and is intended for local experiments. A real deployment would require a separate design review, traces reflecting the target workload and measurements with the actual serving system.
