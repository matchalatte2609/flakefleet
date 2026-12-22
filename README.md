# flakefleet

A Go service that splits a test suite across a fleet of workers, survives workers dying
mid-run, and separates flaky tests from real failures.

**Status:** early development. Nothing runs end to end yet. See [PLAN.md](PLAN.md) for the
design and [PROGRESS.md](PROGRESS.md) for where the build is.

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

Set `FLAKEFLEET_DB_PORT` to use another port.

### Web UI

Needs Node 22.12 or newer.

```sh
cd web
npm ci
npm run dev     # local dev server
npm run build   # type-check and build
```
