.PHONY: admin worker

MODULES = $(shell go list -f '{{.Dir}}/...' -m)
KOUADM = cargo run -q -p kouadm --

default: help

help:									## Show this help
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(firstword $(MAKEFILE_LIST)) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}'

dev:									## Start the API on port 3100
	@go run ./server/api/cmd/api

admin: admin-certs						## Start the admin API on port 3101 with the dev certificates
	@cargo run -q -p kourou-admin-server

admin-certs: .certs/admin-server.pem .certs/kouadm/dev/client.pem	## Issue dev ML-DSA admin certificates and the default kouadm profile into .certs/ if missing

.certs/ca.pem:
	@$(KOUADM) certs ca .certs

.certs/admin-server.pem: .certs/ca.pem
	@$(KOUADM) certs server .certs localhost

.certs/kouadm/dev/client.pem: .certs/ca.pem
	@KOUADM_HOME=.certs/kouadm $(KOUADM) certs profile .certs dev https://localhost:3101
	@KOUADM_HOME=.certs/kouadm $(KOUADM) profiles use dev

worker:									## Start the worker checking stored models
	@go run ./server/worker/cmd/worker

build:									## Build the binaries into bin/
	@go build -o bin/ work
	@cargo build -q --release -p kouadm -p kourou-admin-server
	@cp target/release/kouadm target/release/admin bin/

test:									## Run the tests
	@go test work
	@cargo test -q --workspace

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

lint-check: go-lint-check rust-lint-check	## Lint without writing fixes

go-lint-check:
	@golangci-lint run $(MODULES)

rust-lint-check:
	@cargo clippy -q --workspace --all-targets -- -D warnings

lint-apply:								## Lint and write fixes
	@golangci-lint run --fix $(MODULES)
	@cargo clippy -q --workspace --all-targets --fix --allow-dirty -- -D warnings

fmt-check: go-fmt-check rust-fmt-check	## Check formatting

go-fmt-check:
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)

rust-fmt-check:
	@cargo fmt --check

fmt-apply:								## Format files
	@gofmt -w .
	@cargo fmt

migrate-up:								## Apply pending migrations to DATABASE_URL
	@cargo run -q -p kourou-admin-server -- migrate up

migrate-down:							## Revert the latest migration on DATABASE_URL
	@cargo run -q -p kourou-admin-server -- migrate down

migrate-reset:							## Revert every migration on DATABASE_URL and reapply them
	@cargo run -q -p kourou-admin-server -- migrate reset --yes
