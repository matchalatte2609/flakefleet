# flakefleet

A Go service that splits a test suite across a fleet of workers, survives workers dying
mid-run, and separates flaky tests from real failures.

**[Try the live demo](https://34.198.42.164)**: start a run, then kill a worker.

![A run of the shop suite: a worker is killed, its tests go back in the queue, and the run finishes](docs/demo.gif)

*Recorded at twice real speed from a copy of the demo on a laptop.*

The demo runs only built-in sample suites, some of whose tests fail, hang or are flaky on purpose.
You get one run at a time, it is ended after 60 s, and you can only kill workers of your own run.

## How it works

```
 browser, ff, LLM agent ──HTTP──▶ coordinator ──▶ PostgreSQL
                                      ▲
                                      │ gRPC: claim, heartbeat, report
                          worker   worker   worker   worker
```

- Workers ask for work: a shard of tests, leased to them for 15 s and renewed by heartbeats.
- A worker that dies stops renewing. Its tests go back in the queue for whichever worker claims
  them next. A late result under the old lease is rejected.
- A test may run more than once, but its result is recorded once.
- A failed test is rerun. One that has both passed and failed with the same test binary is flaky.
- Unchanged tests that passed cleanly can be taken from a cache, an LLM agent can ask why a run
  failed, and the whole thing runs on Docker Compose or Kubernetes.

[PLAN.md](PLAN.md) has the design and [PROGRESS.md](PROGRESS.md) the decisions made along the way.

## Results

Measured with `ff bench` on one Apple M3 Pro (11 cores), with PostgreSQL in Docker Desktop on the
same machine. Coordinator and workers are separate processes, not separate machines. Each number
comes from a file in [results/](results).

| Question | Result |
| --- | --- |
| Are results lost when workers die? | None lost: 1,000 runs (20,000 tests), 203 workers killed. 637 executions were repeats, and no result was recorded twice |
| How long until a dead worker's test finishes elsewhere? | 16.1 s median, 33.3 s p99, 49.1 s worst, with 15 s leases |
| Do more workers help? | 8 workers against 1: 7.0 times faster for tests that wait, 5.3 times for tests that use the CPU |
| Does longest-first scheduling help? | 18% less time than arrival order with 1 test at a time per worker, 40% less with 4 |
| Are flaky tests caught? | Few, in a single run: 19% with the default 5 reruns. No stable test was called flaky |
| How fast is claiming work? | p50 1.4, 4.1 and 9.6 ms with 1, 8 and 32 claimers |
| What does the result cache save? | 99% of the time of an unchanged, all-passing suite; nothing when a test that hangs has to run again |

### Flaky detection

100 runs of 200 sample tests, 37 of them flaky. A rerun budget of 5 is the default.

| Reruns | Flaky tests caught | 50% flaky test reported as a real failure | Extra executions | Extra test time |
| --- | --- | --- | --- | --- |
| 1 | 11% | 27% of the time | 18% | 73% |
| 3 | 18% | 5% | 48% | 218% |
| 5 | 19% | 0.8% | 76% | 363% |
| 10 | 19% | never, in 900 trials | 146% | 726% |

A test is only rerun after it fails, so in one run a flaky test is caught no more often than it
fails: a test that fails 1% of the time is caught about 1% of the time. What reruns buy is fewer
flaky tests reported as real failures. Most of the extra time is hanging tests reaching their
limit again and again; without them it is 7% at 5 reruns.

### Scaling and scheduling

Medians of 5 runs of 160 tests, each about 200 ms:

| Workers, one test at a time | 1 | 2 | 4 | 8 |
| --- | --- | --- | --- | --- |
| Tests that wait | 35.3 s | 18.0 s | 9.3 s | 5.0 s |
| Tests that use the CPU | 36.6 s | 18.8 s | 10.2 s | 6.9 s |

Medians of 20 runs on 4 workers of 160 waiting tests, mostly short and a few long:

| Tests at once per worker | Arrival order | Longest-first |
| --- | --- | --- |
| 1 | 9.0 s | 7.4 s |
| 4 | 4.2 s | 2.5 s |

### Result cache

A run and then the same run again, both using the cache, on 4 workers of 4 tests at once; medians
of 5:

| Suite | Tests | Taken from the cache | First run | Second run |
| --- | --- | --- | --- | --- |
| 160 passing tests that wait | 160 | 100% | 4.32 s | 0.04 s |
| `library` | 40 | 82.5% | 1.62 s | 0.43 s |
| `shop` | 40 | 80% | 30.3 s | 30.6 s |

Only clean passes are cached, so failing, hanging and flaky tests run again with all their reruns.
30 s is what one hanging test takes when it is run 6 times with a 5 s limit, which is probably why
`shop` gains nothing.

### What these do not show

- The coordinator and the database were never killed, so this says nothing about surviving that.
- The repeat executions are counted by the tests themselves. "No result lost" is what was seen
  in this experiment, not a proof.
- The stable sample tests never fail by chance, and a test is only called flaky after both a
  pass and a failure, so the lack of false alarms says little about real suites.
- Flaky detection that uses results from earlier runs was not measured.
- Scheduling was measured on one suite in one arrival order. Longest-first needs durations from
  an earlier run of the same binary.
- Claim p99 is unsteady: at 32 claimers it ranged from 23 to 73 ms between repetitions.
- The cache key is the binary's hash, the test name and the declared environment. A test that
  depends on anything else, or that skips itself, can be taken from the cache when it should run.

## Try it

```sh
make build
bin/coordinator -suite smoke=bin/smoke.test   # terminal 1
bin/worker                                    # terminal 2
bin/ff run smoke                              # terminal 3
```

The `shop` suite holds 40 sample tests, some of which fail, hang or are flaky on purpose.
To run it with more than one test at a time:

```sh
bin/coordinator -test-timeout 5s -suite shop=bin/shop.test   # terminal 1
bin/worker -parallel 4                                       # terminal 2
bin/ff run shop                                              # terminal 3
```

`make build` also builds four more suites of 40 (`library`, `booking`, `courier`, `ledger`);
give the coordinator one `-suite name=bin/name.test` for each that you want.

Add `-cache` to `ff run` to take earlier clean passes of the same binary instead of running
them again.

Results are kept in memory. To keep them in PostgreSQL, start the database (see below) and
set this before starting the coordinator:

```sh
export FLAKEFLEET_DATABASE_URL='postgres://flakefleet:flakefleet@127.0.0.1:5433/flakefleet?sslmode=disable'
```

### Metrics and traces

Both programs serve Prometheus metrics at `/metrics` on an address of their own, given with
`-metrics`, such as `127.0.0.1:9090`. There is no authentication, so keep it private. Give both programs
`-otlp host:port` to send traces to an OTLP gRPC receiver; one trace then follows a run from
the request that submits it to each recorded result.

### Ask an agent why a run failed

`bin/ff mcp` is an [MCP](https://modelcontextprotocol.io) server over the coordinator's API, with
the tools `list_failures`, `get_attempt_log` and `flake_history`. With a coordinator running, add
it to Claude Code from the repository and ask "why did run 1 fail?":

```sh
claude mcp add flakefleet -- "$PWD/bin/ff" mcp -api http://127.0.0.1:8080
```

The logs it returns are written by the code under test, so treat them as untrusted input.

### Demo limits and Kubernetes

`-demo` allows each visitor one run at a time, ends a run after 60 s and adds a button that kills a
worker holding their tests (something must restart it), and `-web web/dist` serves
the page from the coordinator. A visitor is the address a request comes from; behind a reverse
proxy, name it with `-trusted-proxy`.

`deploy/` has a Dockerfile and Kubernetes manifests. This builds the image, starts a temporary
[kind](https://kind.sigs.k8s.io) cluster, kills a worker pod in the middle of a run and checks
that the run still finishes (needs Docker, kind, kubectl, curl and jq):

```sh
sh deploy/kind-test.sh
```

### Run the public demo

`deploy/compose.yaml` runs the demo on one Linux server: a [Caddy](https://caddyserver.com) proxy
for HTTPS, the coordinator, 4 workers and PostgreSQL. Only the proxy is reachable from outside.
Point a domain name at the server, open ports 80 and 443, and then:

```sh
cp deploy/env.example deploy/.env    # set the domain and a database password
docker compose -f deploy/compose.yaml up -d --build
```

Without a domain, set `SITE_ADDRESS` to the server's public IP address and `CERT=ip`. To build
the image on a faster machine of the same architecture instead of on the server:

```sh
docker compose -f deploy/compose.yaml build coordinator
docker save flakefleet:demo | gzip | ssh user@server 'gunzip | docker load'
```

and leave out `--build` on the server.

Give the domain an IPv4 (A) record only: without IPv6 set up in Docker, all IPv6 visitors would
count as one.

## Experiments

`ff bench` measures the system and writes a results file under `results/`, which records the
machine and the number of repetitions. `queue` times claims against PostgreSQL, and `scaling`
times a run with 1, 2, 4 and 8 workers (about 12 minutes). `scheduling` compares arrival order
with longest-first over 20 repetitions (`-reps 20`, about 20 minutes). `flake` scores the
rerun detector against the sample tests' answer key with 1, 3, 5 and 10 reruns, and needs no
database. `crash` kills workers at random while they work through 1,000 runs, and `cache` times a
run and then the same run again. Run `make build` first, and leave
the machine idle:

```sh
docker compose up -d --wait
export FLAKEFLEET_DATABASE_URL='postgres://flakefleet:flakefleet@127.0.0.1:5433/flakefleet?sslmode=disable'
bin/ff bench queue -note 'say here where the database runs'
bin/ff bench scaling -note 'say here where the database runs'
bin/ff bench scheduling -reps 20 -note 'say here where the database runs'
bin/ff bench flake -reps 100
bin/ff bench crash -note 'say here where the database runs'
bin/ff bench cache -note 'say here where the database runs'
```

## Development

Needs Go 1.26 or newer.

```sh
make check   # vet, lint and tests with the race detector
make fmt     # format the code
make proto   # regenerate Go code after editing proto/
```

The first `make check` downloads and builds the pinned linter, so it takes longer.

### Database

```sh
docker compose up -d --wait   # PostgreSQL on 127.0.0.1:5433
docker compose down
```

Set `FLAKEFLEET_DB_PORT` to use another port. `make check-db` runs the PostgreSQL tests.

### Web UI

Needs Node 22.12 or newer.

```sh
cd web
npm ci
npm run dev     # local dev server; the page needs a coordinator on 127.0.0.1:8080
npm run build   # type-check and build
```
