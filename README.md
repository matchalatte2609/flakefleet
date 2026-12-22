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
```

The first `make check` downloads and builds the pinned linter, so it takes longer.
