GOLANGCI_LINT_VERSION := v2.16.0
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

BUF_VERSION := v1.76.0
BUF := go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION)

TEST_DATABASE_URL := postgres://flakefleet:flakefleet@127.0.0.1:$(or $(FLAKEFLEET_DB_PORT),5433)/flakefleet?sslmode=disable

.PHONY: check check-db fmt vet lint test proto build

check: vet lint test

# The PostgreSQL tests are skipped unless FLAKEFLEET_TEST_DATABASE_URL is set.
check-db:
	docker compose up -d --wait
	FLAKEFLEET_TEST_DATABASE_URL="$(TEST_DATABASE_URL)" go test -race -count=1 ./internal/store/... ./cmd/ff

# Builds the three programs and the sample suites into bin/.
build:
	go build -o bin/ ./cmd/...
	go test -c -o bin/smoke.test ./cmd/ff/testdata/smoke
	for suite in shop library booking courier ledger; do \
		go test -c -o bin/$$suite.test ./corpus/testdata/$$suite || exit 1; \
	done
	go test -c -o bin/sleep.test ./cmd/ff/testdata/scaling/sleep
	go test -c -o bin/cpu.test ./cmd/ff/testdata/scaling/cpu
	go test -c -o bin/mixed.test ./cmd/ff/testdata/scheduling/mixed
	go test -c -o bin/crash.test ./cmd/ff/testdata/crash

# Regenerates the Go code from proto/. The generated files are committed.
proto:
	$(BUF) lint
	$(BUF) generate

fmt:
	$(GOLANGCI_LINT) fmt

vet:
	go vet ./...

# Also fails on unformatted files (see formatters in .golangci.yml).
lint:
	$(GOLANGCI_LINT) run

test:
	go test -race ./...
