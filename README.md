# flakefleet

A Go service that splits a test suite across a fleet of workers, survives workers dying
mid-run, and separates flaky tests from real failures.

**Status:** early development. A coordinator and several workers run a suite end to end, and a
web page shows it live. A dead worker's tests move to another worker, and tests that both pass
and fail are reported as flaky. How well that works has not been measured yet. See
[PLAN.md](PLAN.md) for the design and [PROGRESS.md](PROGRESS.md) for where the build is.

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

### Metrics and traces

The coordinator serves Prometheus metrics at `/metrics` on the API port, with no
authentication. A worker serves its own with `-metrics 127.0.0.1:9100`. Give both programs
`-otlp host:port` to send traces to an OTLP gRPC receiver; one trace then follows a run from
the request that submits it to each recorded result.

Results are kept in memory. To keep them in PostgreSQL, start the database (see below) and
set this before starting the coordinator:

```sh
export FLAKEFLEET_DATABASE_URL='postgres://flakefleet:flakefleet@127.0.0.1:5433/flakefleet?sslmode=disable'
```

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
