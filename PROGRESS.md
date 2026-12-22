# Progress

The agent updates this file at the end of every step. "next" means: do the first unchecked
step below. When a milestone has no steps yet, list its steps here first, then do the first.

**Next step:** confirm CI is green on GitHub (finishes M0), then list the M1 steps and do the first

## M0 Skeleton
- [x] M0.1 Go module, folder layout from PLAN.md, Makefile with `make check`, golangci-lint config, one passing test, .gitignore, short README
- [x] M0.2 All allowed Go dependencies pinned in `go.mod` and kept there by a blank-import file until used, Docker Compose with PostgreSQL, `web/` scaffold with React, Vite and TypeScript
- [x] M0.3 GitHub Actions workflow that runs `make check` with the race detector and builds `web/`

## M1 Contracts
## M2 One test end to end
## M3 Wave 1: A queue, B worker, C live page (helpers)
## M4 Integrate
## M5 Wave 2: A recovery, B flake detection, C telemetry (helpers)
## M6 Experiments and results
## M7 Wave 3: A cache, B MCP tools, C Kubernetes and demo limits (helpers)
## M8 Public demo and final README

## Decisions made along the way
- M0.1: module path is `github.com/matchalatte2609/flakefleet`, assumed from the git user name.
- M0.1: golangci-lint is not installed locally; the Makefile runs a pinned version with `go run`.
- M0.2: allowed Go dependencies, approved by the user: grpc, protobuf, pgx/v5, prometheus/client_golang,
  OpenTelemetry (otel, sdk, OTLP gRPC trace exporter, otelgrpc) and the official MCP Go SDK. Tests use the
  standard library. Ask before adding another.
- M0.2: the development database listens on port 5433, because 5432 was already taken on this machine.
