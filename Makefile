# Everyday commands for the gateway. `make help` lists them.

BIN := bin/gateway

.PHONY: help run run-pretty test vet ci build clean

help: ## List the targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-11s %s\n", $$1, $$2}'

run: ## Run the gateway on :8080 (Ctrl+C to stop)
	go run ./cmd/gateway

run-pretty: build ## Run the built gateway; show each log line raw, then pretty
	$(BIN) | scripts/pretty-logs

test: ## Run the tests
	go test ./...

vet: ## Check formatting and run go vet
	@test -z "$$(gofmt -l .)" || { echo "not gofmt-clean:"; gofmt -l .; exit 1; }
	go vet ./...

ci: vet ## What CI runs: formatting, vet, and every test with the race detector (no cache)
	go test -race -count=1 ./...

build: ## Build the binary into bin/ (ignored by git)
	go build -o $(BIN) ./cmd/gateway

clean: ## Remove bin/
	rm -rf bin
