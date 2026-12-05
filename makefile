default: help

help:									## Show this help
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(firstword $(MAKEFILE_LIST)) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}'

dev:									## Start the API on port 3100
	@go run ./api/cmd/api

worker:									## Start the worker checking stored models
	@go run ./worker/cmd/worker

build:									## Build the binaries into bin/
	@go build -o bin/ ./cmd/... ./api/cmd/... ./worker/cmd/...

test:									## Run the tests
	@go test work

runner-image:							## Build the check runner image
	@docker build -q -t kourou-check runners/check

export-image:							## Build the ONNX Runtime export runner image
	@docker build -q -t kourou-export-onnxruntime -f runners/export/onnxruntime/Dockerfile runners/export

runner-deps:							## Install the export runner dependencies into the current Python
	@python3 -m pip install --require-hashes --extra-index-url https://download.pytorch.org/whl/cpu -r runners/export/onnxruntime/requirements.txt
	@python3 -m pip install --no-build-isolation -e runners/export

runner-lock:							## Lock the export runner dependencies with uv
	@cd runners/export && uv pip compile pyproject.toml --extra onnxruntime --universal --python-version 3.14 --generate-hashes -o onnxruntime/requirements.txt

runner-test:							## Run the check and export runner tests with local Python
	@cd runners/check && python3 -m unittest
	@python3 -m unittest discover -s runners/export/tests

lint-check:								## Lint without writing fixes
	@golangci-lint run ./... ./api/... ./worker/...

lint-apply:								## Lint and write fixes
	@golangci-lint run --fix ./... ./api/... ./worker/...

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
