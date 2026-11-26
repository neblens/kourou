default: help

help:									## Show this help
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(firstword $(MAKEFILE_LIST)) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}'

dev:									## Start the API on port 3100
	@go run ./cmd/api

worker:									## Start the worker checking stored models
	@go run ./cmd/worker

build:									## Build the binaries into bin/
	@go build -o bin/ ./cmd/...

test:									## Run the tests
	@go test ./...

runner-image:							## Build the check runner image
	@docker build -q -t kourou-check runners/check

runner-test:							## Run the check runner tests with local Python
	@cd runners/check && python3 -m unittest

lint-check:								## Lint without writing fixes
	@golangci-lint run

lint-apply:								## Lint and write fixes
	@golangci-lint run --fix

fmt-check:								## Check formatting
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)

fmt-apply:								## Format files
	@gofmt -w .

migrate-up:								## Apply pending migrations to DATABASE_URL
	@go run ./cmd/migrate up

migrate-down:							## Revert the latest migration on DATABASE_URL
	@go run ./cmd/migrate down

migrate-reset:							## Revert every migration on DATABASE_URL and reapply them
	@go run ./cmd/migrate reset --yes
