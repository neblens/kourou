.PHONY: admin worker

MODULES = $(shell go list -f '{{.Dir}}/...' -m)
MLDSA_REQ = openssl req -x509 -newkey mldsa65 -provparam ml-dsa.output_formats=seed-only -nodes -keyout $(@:.pem=.key) -out $@
MLDSA_LEAF = $(MLDSA_REQ) -days 3650 -CA .certs/ca.pem -CAkey .certs/ca.key -addext basicConstraints=critical,CA:FALSE

default: help

help:									## Show this help
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(firstword $(MAKEFILE_LIST)) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}'

dev:									## Start the API on port 3100
	@go run ./server/api/cmd/api

admin: admin-certs						## Start the admin API on port 3101 with the dev certificates
	@go run ./server/admin/cmd/admin

admin-certs: .certs/admin-server.pem .certs/kouadm/dev/client.pem	## Issue dev ML-DSA admin certificates and the default kouadm profile into .certs/ if missing

.certs/ca.pem:
	@mkdir -p .certs
	@$(MLDSA_REQ) -days 3650 -subj /CN=kourou-dev-ca -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign

.certs/admin-server.pem: .certs/ca.pem
	@$(MLDSA_LEAF) -subj /CN=localhost -addext subjectAltName=DNS:localhost -addext extendedKeyUsage=serverAuth

.certs/kouadm/dev/client.pem: .certs/ca.pem
	@mkdir -p $(@D)
	@$(MLDSA_LEAF) -subj /CN=kourou-dev-operator -addext extendedKeyUsage=clientAuth
	@cp .certs/ca.pem $(@D)/ca.pem
	@echo https://localhost:3101 > $(@D)/url
	@echo dev > .certs/kouadm/_default

worker:									## Start the worker checking stored models
	@go run ./server/worker/cmd/worker

build:									## Build the binaries into bin/
	@go build -o bin/ work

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
	@golangci-lint run $(MODULES)

lint-apply:								## Lint and write fixes
	@golangci-lint run --fix $(MODULES)

fmt-check:								## Check formatting
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)

fmt-apply:								## Format files
	@gofmt -w .

migrate-up:								## Apply pending migrations to DATABASE_URL
	@go run ./server/api/cmd/migrate up

migrate-down:							## Revert the latest migration on DATABASE_URL
	@go run ./server/api/cmd/migrate down

migrate-reset:							## Revert every migration on DATABASE_URL and reapply them
	@go run ./server/api/cmd/migrate reset --yes
