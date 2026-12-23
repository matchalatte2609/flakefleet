# Progress

The agent updates this file at the end of every step. "next" means: do the first unchecked
step below. When a milestone has no steps yet, list its steps here first, then do the first.

**Next step:** none, the plan is done

## M0 Skeleton
- [x] M0.1 Go module, folder layout from PLAN.md, Makefile with `make check`, golangci-lint config, one passing test, .gitignore, short README
- [x] M0.2 All allowed Go dependencies pinned in `go.mod` and kept there by a blank-import file until used, Docker Compose with PostgreSQL, `web/` scaffold with React, Vite and TypeScript
- [x] M0.3 GitHub Actions workflow that runs `make check` with the race detector and builds `web/`

## M1 Contracts
- [x] M1.1 `.proto` file for the worker-to-coordinator gRPC calls, generated Go code, `make proto`
- [x] M1.2 Domain types and test state rules in `internal/core`, with an injected clock
- [x] M1.3 Interfaces in `internal/core` that the lanes build against
- [x] M1.4 In-memory fakes and the contract tests that the real versions must also pass
## M2 One test end to end
- [x] M2.1 gRPC server in `internal/rpc` over `core.Queue`, publishing state changes
- [x] M2.2 Worker: a minimal one-process-per-test runner and the claim, run, report loop
- [x] M2.3 `coordinator` and `worker` commands, with a small HTTP API to create and read a run
- [x] M2.4 `ff run`, and an end-to-end test with separate processes
## M3 Wave 1: A queue, B worker, C live page (helpers)
- [x] M3.0 Test database for local runs and CI (main agent)
- [x] M3-A PostgreSQL store that passes the `core.Store` contract
- [x] M3-B Worker pool, process-group timeouts, first 40 sample tests
- [x] M3-C JSON API, event stream with resume, web run page on fake data
## M4 Integrate
- [x] M4.1 Coordinator keeps runs in PostgreSQL (`-database` or `FLAKEFLEET_DATABASE_URL`, memory without one)
- [x] M4.2 Worker refuses a test binary whose hash differs from the run's
- [x] M4.3 Live events from the coordinator's own runs, published in order
- [x] M4.4 `-parallel` flag for `cmd/worker`; `make build` also builds the 40 samples as `bin/shop.test`
- [x] M4.5 All 40 samples run across 4 workers and appear live on the page, with an end-to-end test

Nothing serves `web/dist` yet; that is left to M7-C or M8.
## M5 Wave 2: A recovery, B flake detection, C telemetry (helpers)
- [x] M5.0 Shared groundwork (main agent): worker heartbeats, the run's trace passed to workers, past test
  durations in `core.Runs`, and a pluggable `core.Sharder` in the API
- [x] M5-A (`store`, `sched`, `rpc`) Expire leases and publish what goes back to `QUEUED` under `rpc`'s read
  lock; limit how often a shard is requeued, after which tests without a result become `FAILED`; a
  longest-first `core.Sharder`
- [x] M5-B (`flake`, `corpus`) Rerun and history detectors; 200 sample tests with an answer key that the
  detector cannot read. `corpus/testdata/shop` stays at 40, which the end-to-end test counts on
- [x] M5-C (`telemetry`, `httpapi`, `web`, `deploy`) Metrics and traces as wrappers around the `core`
  interfaces and gRPC, so no other lane's files change; `httpapi` sets `RunSpec.TraceParent`; worker timeline
- [x] M5.1 Join in `cmd/` (main agent): expiry timer, sharder, detector, telemetry. Check that a killed
  worker's tests finish elsewhere, a late result is rejected, and one trace covers submit to result
## M6 Experiments and results
- [x] M6.1 `ff bench`, its results files in `results/`, and the queue experiment (1, 8 and 32 claimers)
- [x] M6.2 Scaling: 1, 2, 4 and 8 workers, sleeping and CPU-heavy tests reported separately
- [x] M6.3 Scheduling: arrival order against longest-first, median of 20 runs
- [x] M6.4 Flake detection: rerun budgets 1, 3, 5 and 10; precision, recall and extra compute
- [x] M6.5 Crash safety: 1,000 runs with workers killed at random; lost results, duplicate executions,
  recovery time p50 and p99
- [x] M6.6 README table of the measured numbers, weak results included
## M7 Wave 3: A cache, B MCP tools, C Kubernetes and demo limits (helpers)
- [x] M7.0 Shared groundwork (main agent): `RunSpec.UseCache`, `TestStatus.Cached`, `core.Aborter`, and API
  endpoints for a run's failures, a test's attempts and its history
- [x] M7-A (`store`, `sched`, `rpc`) Result cache; `Abort`
- [x] M7-B (`mcp`) `list_failures`, `get_attempt_log` and `flake_history` over the HTTP API
- [x] M7-C (`httpapi`, `telemetry`, `web`, `deploy`) Docker images, Kubernetes manifests, demo limits (one run
  at a time per visitor, 60-second cap), bounded events, `/metrics` kept private, the built page served
- [x] M7.1 Join in `cmd/` (main agent): wire the above, `ff mcp`, `ff run -cache`, the cache experiment, and
  check the three done-whens

## M8 Public demo and final README
- [x] M8.1 Kill-a-worker button: a visitor can kill a worker that holds a test of their own run
- [x] M8.2 Docker Compose setup for one server, with HTTPS in front
- [x] M8.3 Put it on an AWS EC2 server (the user creates the account and server)
- [x] M8.4 Demo GIF and final README

## Decisions made along the way
- M0.1: module path is `github.com/matchalatte2609/flakefleet`, assumed from the git user name.
- M0.1: golangci-lint is not installed locally; the Makefile runs a pinned version with `go run`.
- M0.2: allowed Go dependencies, approved by the user: grpc, protobuf, pgx/v5, prometheus/client_golang,
  OpenTelemetry (otel, sdk, OTLP gRPC trace exporter, otelgrpc) and the official MCP Go SDK. Tests use the
  standard library. Ask before adding another.
- M0.2: the development database listens on port 5433, because 5432 was already taken on this machine.
- M1.1: workers report each execution and the coordinator decides on reruns. A shard carries the test
  binary's path, so workers must be able to read that path (shared disk or baked into the image).
- M1.1: `buf` and the two protoc plugins run through `go run` at pinned versions.
- M1.2: a timeout is rerun like a failure. A rerun budget of 5 means up to 6 executions. When all fail,
  the last outcome picks `FAILED` or `TIMED_OUT`.
- M1.3: a lease stays held past its expiry until `ExpireLeases` takes it back. Live events are kept in
  memory only. The result cache interface is left for M7-A.
- M2.2: a test the worker cannot run at all gets no result and stays `LEASED`. Until M5-A adds expiry, such
  a run never finishes. A timeout kills only the test process; killing its children is M3-B. A skipped
  test currently counts as passed.
- M2.3: the API runs only suites named at coordinator start (`-suite name=path`), never a path from a
  request. Both ports listen on 127.0.0.1 and have no authentication. Shards hold 10 tests.
- M4.2: a test whose binary has changed gets no result and stays `LEASED`. Once M5-A expires leases, such a
  shard would requeue forever unless M5-A limits it.
- M4.3: `rpc` keeps each test's events in order with a lock. M5-A must publish the events of
  `ExpireLeases` under its read side. The coordinator keeps every event in memory until it stops, so the
  public demo (M7-C or M8) needs a bound.
- M5-A: tests with no known duration are claimed first. Ten expired leases at 15 s is 150 s, longer than
  the public demo's 60 s cap (M7-C). Batches of 10 put the 10 longest tests together, so M6 must measure
  longest-first before claiming a gain.
- M5-B: `History` reruns as `Rerun` does, and keeps a test `FLAKY` once it has passed and failed at a hash.
  M6's rerun-budget comparison needs `Rerun` or a fresh database each time.
- M5-C: `/metrics` shares the API port with no authentication; the public demo must block it (M7-C or M8).
- M5.1: a worker killed with SIGKILL cannot stop the tests it was running; they end on their own, at the
  latest 30 s after their time limit. The one-trace check across real processes was done by hand; the
  automated one (`internal/telemetry`) runs in one process. All 200 samples took 34 s on 4 workers of 4,
  and the timeline took about 25 ms per 40-test run on PostgreSQL.
- M6.4: the default rerun budget stays 5. In one run, recall cannot exceed a test's failure rate, and more
  reruns hardly raise it past 3; what they buy is fewer flaky tests taken for real failures (of 900 trials
  of the 50% tests: 240, 44, 7 and 0 at budgets 1, 3, 5 and 10). `History` across runs was not measured.
- M7.0: the cache is off unless a run asks for it, so a test is never skipped without someone choosing that.
  A run stopped at its time limit will show its unfinished tests as `TIMED_OUT`; the states are unchanged.
- M7-A: a skipped test counts as passed, so it is now cached too. The cache is never evicted.
- M7-C: a visitor is a source address (IPv6 cut to /64). The 60 s cap starts when the run is created, so
  waiting counts. The limits are in memory, so a run left by an earlier coordinator is not capped. Event
  streams and request rate are unbounded. Use a 5 s test timeout in the demo. The image also offers the
  `sleep` and `smoke` suites.
- M7.1: the cache and the worker-pod test are checked; asking Claude Code about a failed run is left to
  try by hand (a test asks the same tools over stdio). `kind-test.sh` is not run by CI.
- M8: the user chose AWS EC2, and that visitors can only kill workers during their own run (one kill
  per 10 s). The order travels on heartbeat and report answers; the worker exits without reporting, and
  its supervisor must restart it (`restart: always` in Compose).
- M8.2: checked on Docker Desktop with plain HTTP and Caddy's own `localhost` certificate. Still to check
  on the server (M8.3): a real certificate, and that Caddy sees visitors' own addresses. To do: make
  `shop` the page's default suite, as `library` finishes too fast to kill a worker.
- M8.3: live on a t4g.small (arm64, 2 GB) by IP address, with a six-day Let's Encrypt certificate that
  Caddy renews; no renewal has been seen yet. The image is built on the Mac and copied over. Checked:
  visitors' own addresses reach the coordinator, a faked one is ignored, and the kill button works. A
  reboot has not been tried. To move to a domain, change `SITE_ADDRESS` and `CERT` in `deploy/.env`.
- M8.4: `docs/demo.gif` was recorded from the Compose setup on the Mac with headless Chrome. The server
  still has the earlier wording of the kill message until its image is updated.
