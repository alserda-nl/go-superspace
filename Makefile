GOLANGCI_VERSION := 2.12.2

help: ## Show this help.
	@egrep -h '\s##\s' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m  %-30s\033[0m %s\n", $$1, $$2}'

.PHONY: lint
lint: ## Run golangci-lint
	@golangci-lint run --timeout 5m

.PHONY: test
test: ## Run every test
	@go test -count=1 -race ./...

# Only tests/ runs against the real API: the guard in its TestMain lets it read there, and write the test zone's records only.
.PHONY: test-zone
test-zone: ## Run the end-to-end tests against the zone SUPERSPACE_TEST_ZONE names
	@test -n "$$SUPERSPACE_API_KEY" && test -n "$$SUPERSPACE_TEST_ZONE" || { echo "test-zone needs SUPERSPACE_API_KEY and SUPERSPACE_TEST_ZONE"; exit 1; }
	@SUPERSPACE_REAL_API=1 go test -count=1 -v -timeout 30m ./tests/

.PHONY: cover
cover: ## Run every test and print how much of the module they cover
	@go test -count=1 -race -coverpkg=./... -coverprofile=coverage.out ./...
	@go tool cover -func=coverage.out | tail -n 1

.PHONY: install-golangci
install-golangci: ## Install golangci-lint
	@curl -sSfL https://raw.githubusercontent.com/golangci/golangci-lint/v$(GOLANGCI_VERSION)/install.sh | sh -s -- -b $$(go env GOPATH)/bin v$(GOLANGCI_VERSION)
