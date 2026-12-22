GOLANGCI_LINT_VERSION := v2.16.0
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

BUF_VERSION := v1.76.0
BUF := go run github.com/bufbuild/buf/cmd/buf@$(BUF_VERSION)

.PHONY: check fmt vet lint test proto build

check: vet lint test

# Builds the three programs and the one-test sample suite into bin/.
build:
	go build -o bin/ ./cmd/...
	go test -c -o bin/smoke.test ./cmd/ff/testdata/smoke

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
