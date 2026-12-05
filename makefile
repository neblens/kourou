.PHONY: admin worker

default: help

help:									## Show this help
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(firstword $(MAKEFILE_LIST)) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}'

dev:									## Start the API on port 3100
	@go run ./api/cmd/api

admin: admin-certs						## Start the admin API on port 3101 with the dev certificates
	@go run ./admin/cmd/admin

admin-certs: .certs/admin-server.pem .certs/admin-client.pem	## Issue dev ML-DSA admin certificates into .certs/ if missing

.certs/ca.pem:
	@mkdir -p .certs
	@openssl req -x509 -newkey mldsa65 -provparam ml-dsa.output_formats=seed-only -nodes -keyout .certs/ca.key -out $@ -days 3650 -subj /CN=kourou-dev-ca -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign

.certs/admin-server.pem: .certs/ca.pem
	@openssl req -x509 -newkey mldsa65 -provparam ml-dsa.output_formats=seed-only -nodes -keyout .certs/admin-server.key -out $@ -days 365 -subj /CN=localhost -CA .certs/ca.pem -CAkey .certs/ca.key -addext basicConstraints=critical,CA:FALSE -addext subjectAltName=DNS:localhost -addext extendedKeyUsage=serverAuth

.certs/admin-client.pem: .certs/ca.pem
	@openssl req -x509 -newkey mldsa65 -provparam ml-dsa.output_formats=seed-only -nodes -keyout .certs/admin-client.key -out $@ -days 365 -subj /CN=kourou-dev-operator -CA .certs/ca.pem -CAkey .certs/ca.key -addext basicConstraints=critical,CA:FALSE -addext extendedKeyUsage=clientAuth

worker:									## Start the worker checking stored models
	@go run ./worker/cmd/worker

build:									## Build the binaries into bin/
	@go build -o bin/ ./cmd/... ./api/cmd/... ./admin/cmd/... ./worker/cmd/...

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
	@golangci-lint run ./... ./admin/... ./api/... ./worker/...

lint-apply:								## Lint and write fixes
	@golangci-lint run --fix ./... ./admin/... ./api/... ./worker/...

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
