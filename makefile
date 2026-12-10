.PHONY: admin

MODULES = $(shell go list -f '{{.Dir}}/...' -m)
KOUADM = go run ./client/cmd/kouadm

default: help

help:									## Show this help
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(firstword $(MAKEFILE_LIST)) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}'

dev:									## Start the API on port 3100
	@DATABASE_URL=$$API_DATABASE_URL go run ./server/api/cmd/api

admin: admin-certs						## Start the admin API on port 3101 with the dev certificates
	@DATABASE_URL=$$ADMIN_DATABASE_URL go run ./server/admin/cmd/admin

admin-certs: .certs/admin-server.pem .certs/kouadm/dev/client.pem	## Issue dev ML-DSA admin certificates and the default kouadm profile into .certs/ if missing

.certs/ca.pem:
	@$(KOUADM) certs ca .certs

.certs/admin-server.pem: .certs/ca.pem
	@$(KOUADM) certs server .certs localhost

.certs/kouadm/dev/client.pem: .certs/ca.pem
	@KOUADM_HOME=.certs/kouadm $(KOUADM) certs profile .certs dev https://localhost:3101
	@KOUADM_HOME=.certs/kouadm $(KOUADM) profiles use dev

build:									## Build the binaries into bin/
	@go build -o bin/ work

test:									## Run the tests
	@go test work

lint-check:								## Lint the Go code and check the other files with Biome, without writing fixes
	@golangci-lint run $(MODULES)
	@pnpm exec biome check

lint-apply:								## Lint the Go code and check the other files with Biome, writing fixes
	@golangci-lint run --fix $(MODULES)
	@pnpm exec biome check --write

fmt-check:								## Check formatting
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)

fmt-apply:								## Format files
	@gofmt -w .

migrate-up:								## Apply the admin then the api pending migrations to DATABASE_URL
	@go run ./server/admin/cmd/admin migrate up
	@go run ./server/api/cmd/api migrate up

migrate-down:							## Revert the latest api then the latest admin migration on DATABASE_URL
	@go run ./server/api/cmd/api migrate down
	@go run ./server/admin/cmd/admin migrate down

migrate-reset:							## Revert every admin and api migration on DATABASE_URL and reapply them
	@go run ./server/admin/cmd/admin migrate reset --yes
	@go run ./server/api/cmd/api migrate reset --yes
