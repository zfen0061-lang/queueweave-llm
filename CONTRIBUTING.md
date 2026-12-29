# Contributing to QueueWeave LLM

A small trace that disproves a scheduling assumption is a useful contribution. Reproduce it on the CLI first, then include the config, observed order, expected order and engine version. Use fictional identifiers and synthetic service times. Do not post access tokens, production logs, prompts, or actual customer names.

## Check a change

Use Go 1.23 or later. The module has no third-party Go dependencies.

```sh
gofmt -l .
go vet ./...
go test -count=1 ./...
go test -race -count=1 ./...
go run ./cmd/offline -out QueueWeave.html
```

The race detector requires cgo and a compatible compiler. See [verification](docs/verification.md) for optional browser and benchmark checks.

* For queue changes, compare against the [reference model](internal/sched/model_test.go) and test invalidation of pending work.
* For clock changes, specify tie ordering and compare against the [small-trace oracle](internal/sim/oracle_test.go).
* For browser changes, try the same input on the offline page and local server, in both languages.
* For a new experiment, record your question, input provenance, denominator and failure criterion. Include the baseline and negative outcomes. Leave the [reference selection](docs/decision-plan.md) unchanged.

In a pull request, explain the user-visible issue, why the change works, how it was tested and what remains unknown. Include a minimal regression test when possible.
