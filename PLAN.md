# flakefleet: plan

flakefleet is a Go service that splits a test suite across a fleet of workers, survives
workers dying mid-run, and separates flaky tests from real failures. A live page shows it
happening. It is a portfolio project, so correctness, measured results and a working public
demo matter more than extra features.

## Architecture

```
  Web UI (C)            ff CLI            MCP server (B)
      | HTTP + SSE         | HTTP              | HTTP
      v                    v                   v
+-------------------- coordinator (one Go binary) --------------------+
| HTTP API (C) | Scheduler (A) | Flake detector (B) | gRPC server (A) |
+---------------------------------------------------------------------+
      | SQL                                    ^ gRPC, workers call in
      v                                        |
  PostgreSQL (A)                          Workers, 1 to N (B)
```

- **Web UI**: React and TypeScript. Live test grid, worker timeline, kill-a-worker button.
- **ff CLI**: submits a suite, follows a run, runs the experiments.
- **MCP server**: lets an LLM agent ask why a run failed.
- **PostgreSQL**: the only durable state (runs, tests, leases, attempts, result cache). Any
  worker, or the coordinator, can die and restart without losing a recorded result.
- **Workers**: a goroutine pool that runs one OS process per test, with timeouts.

| Path | Holds | Owner |
| --- | --- | --- |
| `proto/`, `internal/core/`, `cmd/`, `go.mod` | gRPC contract, domain types, interfaces, wiring | Main agent, never a helper |
| `internal/store/`, `internal/sched/`, `internal/rpc/` | PostgreSQL queries, leases, sharding, gRPC server | Lane A: control plane |
| `internal/worker/`, `internal/flake/`, `internal/mcp/`, `corpus/` | Test execution, flake detection, MCP tools, sample tests | Lane B: execution |
| `internal/httpapi/`, `internal/telemetry/`, `web/`, `deploy/` | JSON API, live events, metrics, UI, Docker, Kubernetes | Lane C: surface |

## Decisions

These are settled. Ask before changing one.

| Topic | Decision |
| --- | --- |
| Unit of work | A shard is a batch of tests. Each test attempt runs in its own OS process from a precompiled Go test binary. |
| Who starts the conversation | Workers pull. The coordinator never dials a worker. |
| Leases | A worker claims a shard for 15 seconds and extends it by heartbeat every 5. An expired lease goes back in the queue. |
| Fencing | Every claim raises an attempt number. A result carrying an old number is rejected. |
| Guarantee | A test may execute more than once; its result is recorded once. Never claim "exactly-once execution". |
| Test states | `QUEUED`, `LEASED`, `PASSED`, `FAILED`, `FLAKY`, `TIMED_OUT` |
| Flaky means | The same test, at the same binary hash, has both passed and failed. |
| Reruns | A failed test reruns until it passes (`FLAKY`) or uses up its budget (`FAILED`). Default budget: 5, tuned by experiment. |
| Cache | Key is binary hash plus test name plus declared environment. Only clean passes are cached. |
| Time | All timing code takes an injected clock, so lease tests never sleep. |
| Database access | `pgx` with hand-written SQL, no ORM. |
| Public demo | Visitors run only the built-in suites, never uploaded code. One run at a time per visitor, 60-second cap. |

## Milestones

M3, M5 and M7 each split into three lanes that helper agents build at the same time. The
other milestones are mostly shared files, so the main agent builds them alone. If time runs
short, stop after M6 and skip to M8.

| # | Build | Done when |
| --- | --- | --- |
| M0 | Repo, `make check`, linter, CI, all dependencies in `go.mod` | An empty test passes in CI with the race detector on |
| M1 | `.proto` files, domain types, interfaces, in-memory fakes, contract tests | Fakes pass the contract tests that the real versions must pass later |
| M2 | One coordinator, one worker, one test, all in memory | `ff run` prints a pass from a separate worker process |
| M3-A | PostgreSQL store, lease and complete queries | 32 concurrent claimers never hold the same shard |
| M3-B | Worker pool, one process per test, timeouts, first 40 sample tests | A hanging test is killed with its child processes and reported `TIMED_OUT` |
| M3-C | JSON API, event stream, run page on fake data | The page updates live and recovers after a dropped connection |
| M4 | Join the three lanes | All 40 sample tests run across 4 workers and appear live |
| M5-A | Heartbeats, lease expiry, fencing, longest-first order | A killed worker's tests finish elsewhere; a late result is rejected |
| M5-B | Rerun and history detectors, full 200-test corpus with an answer key | The detector is scored against the key, which it cannot read |
| M5-C | Prometheus metrics, OpenTelemetry traces, worker timeline | One trace covers a test from submit to result |
| M6 | Run the experiments, write up the results | The README table holds measured numbers from `ff bench` |
| M7-A | Result cache | An unchanged second run skips every cached pass |
| M7-B | MCP server: `list_failures`, `get_attempt_log`, `flake_history` | Claude Code answers "why did run 12 fail?" using the tools |
| M7-C | Docker images, Kubernetes manifests, demo limits | A local `kind` cluster loses a worker pod mid-run and the run still finishes |
| M8 | Public demo on one small VM with Docker Compose, final README with a demo GIF | A stranger can open the link, start a run and kill a worker |

## Experiments

Each experiment is an `ff bench` subcommand that writes a results file, so anyone can rerun
it. Record the machine, core count and number of repetitions with every result. Report weak
results as they are.

| Experiment | Compare | Report |
| --- | --- | --- |
| Crash safety | 1,000 runs with workers killed at random moments | Lost results (target 0), duplicate executions, recovery time p50 and p99 |
| Flake detection | Rerun budgets of 1, 3, 5 and 10 on tests that fail 1%, 5%, 20% and 50% of the time | Precision, recall and extra compute at each budget |
| Scheduling | Arrival order against longest-first | Total run time, median of 20 runs |
| Scaling | 1, 2, 4 and 8 workers | Speedup, with sleeping tests and CPU-heavy tests reported separately |
| Queue | 1, 8 and 32 concurrent claimers | Claim latency p50 and p99 |
| Cache (after M7-A) | First run against an unchanged second run | Time saved and hit rate |
