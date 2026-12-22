GOLANGCI_LINT_VERSION := v2.16.0
GOLANGCI_LINT := go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION)

.PHONY: check fmt vet lint test

check: vet lint test

fmt:
	$(GOLANGCI_LINT) fmt

vet:
	go vet ./...

# Also fails on unformatted files (see formatters in .golangci.yml).
lint:
	$(GOLANGCI_LINT) run

test:
	go test -race ./...
