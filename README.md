# flakefleet

A Go service that splits a test suite across a fleet of workers, survives workers dying
mid-run, and separates flaky tests from real failures.

**Status:** early development. A coordinator and several workers run a suite end to end, and a
web page shows it live. A dead worker's tests move to another worker, and tests that both pass
and fail are reported as flaky. See [Results](#results) for how well that works,
[PLAN.md](PLAN.md) for the design and [PROGRESS.md](PROGRESS.md) for where the build is.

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
- The result cache is not built yet, so it has not been measured.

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

Results are kept in memory. To keep them in PostgreSQL, start the database (see below) and
set this before starting the coordinator:

```sh
export FLAKEFLEET_DATABASE_URL='postgres://flakefleet:flakefleet@127.0.0.1:5433/flakefleet?sslmode=disable'
```

### Metrics and traces

The coordinator serves Prometheus metrics at `/metrics` on the API port, with no
authentication. A worker serves its own with `-metrics 127.0.0.1:9100`. Give both programs
`-otlp host:port` to send traces to an OTLP gRPC receiver; one trace then follows a run from
the request that submits it to each recorded result.

## Experiments

`ff bench` measures the system and writes a results file under `results/`, which records the
machine and the number of repetitions. `queue` times claims against PostgreSQL, and `scaling`
times a run with 1, 2, 4 and 8 workers (about 12 minutes). `scheduling` compares arrival order
with longest-first over 20 repetitions (`-reps 20`, about 20 minutes). `flake` scores the
rerun detector against the sample tests' answer key with 1, 3, 5 and 10 reruns, and needs no
database. `crash` kills workers at random while they work through 1,000 runs. Run `make build` first, and leave
the machine idle:

```sh
docker compose up -d --wait
export FLAKEFLEET_DATABASE_URL='postgres://flakefleet:flakefleet@127.0.0.1:5433/flakefleet?sslmode=disable'
bin/ff bench queue -note 'say here where the database runs'
bin/ff bench scaling -note 'say here where the database runs'
bin/ff bench scheduling -reps 20 -note 'say here where the database runs'
bin/ff bench flake -reps 100
bin/ff bench crash -note 'say here where the database runs'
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
