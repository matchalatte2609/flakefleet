# flakefleet

A Go service that splits a test suite across a fleet of workers, survives workers dying
mid-run, and separates flaky tests from real failures.

**Status:** early development. A coordinator and several workers run a suite end to end, and a
web page shows it live. Surviving dead workers and detecting flaky tests are not finished. See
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

Results are kept in memory. To keep them in PostgreSQL, start the database (see below) and
set this before starting the coordinator:

```sh
export FLAKEFLEET_DATABASE_URL='postgres://flakefleet:flakefleet@127.0.0.1:5433/flakefleet?sslmode=disable'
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
