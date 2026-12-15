# Everyday commands for the gateway. `make help` lists them.

BIN := bin/gateway

.PHONY: help run run-pretty test vet ci build image clean infra-check infra-bootstrap infra-init infra-plan infra-apply infra-down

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

build: ## Build the gateway, hmg-keys and hmg-ask into bin/ (ignored by git)
	go build -o $(BIN) ./cmd/gateway
	go build -o bin/hmg-keys ./cmd/hmg-keys
	go build -o bin/hmg-ask ./cmd/hmg-ask

image: ## Build the container image locally (linux/arm64), as CI and ECR get it
	docker buildx build --platform linux/arm64 --provenance=false -t hybrid-model-gateway:dev --load .

clean: ## Remove bin/
	rm -rf bin

# Infrastructure (infra/). Run with AWS credentials for the project account,
# e.g. AWS_PROFILE=edu-classwork-developer.
TF := terraform -chdir=infra

# infra-check uses its own working directory (TF_DATA_DIR), so it never
# touches the one infra-init connected to the real state, and needs no AWS
# access even on a machine where infra/ is already initialized.
CHECK := TF_DATA_DIR=.terraform-check

infra-check: ## Check Terraform formatting, validate, and run terraform test (no AWS access)
	terraform fmt -check -recursive infra
	$(CHECK) terraform -chdir=infra/bootstrap init -backend=false -input=false >/dev/null
	$(CHECK) terraform -chdir=infra/bootstrap validate
	$(CHECK) terraform -chdir=infra/bootstrap test
	$(CHECK) $(TF) init -backend=false -input=false >/dev/null
	$(CHECK) $(TF) validate
	$(CHECK) $(TF) test

infra-bootstrap: ## One time: create the state bucket and write infra/backend.hcl
	terraform -chdir=infra/bootstrap init -input=false
	terraform -chdir=infra/bootstrap apply
	terraform -chdir=infra/bootstrap output -raw backend_config > infra/backend.hcl

infra-init: ## Connect infra/ to its state bucket
	$(TF) init -input=false -backend-config=backend.hcl

infra-plan: ## Show what infra-apply would change
	$(TF) plan -input=false -out=tfplan

infra-apply: ## Apply the plan made by infra-plan
	$(TF) apply -input=false tfplan
	rm -f infra/tfplan

infra-down: ## Tear everything down, asking before each step (scripts/teardown)
	scripts/teardown
