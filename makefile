MODULES = $(shell go list -f '{{.Dir}}/...' -m)
KOUADM = go run ./cli/kouadm
REGISTER_DEV_OPERATOR = sql=$$($(KOUADM) --home .certs/kouadm operators link dev --output sql --ca .certs/ca.pem) && fingerprint=$$(printf '%s' "$$sql" | sed "s/.*, '\([0-9a-f]*\)'.*/\1/") && printf "UPDATE admin.operators SET revoked_at = now() WHERE name = 'dev' AND revoked_at IS NULL AND fingerprint <> '%s';\n%s\n" "$$fingerprint" "$$sql" | psql -q -v ON_ERROR_STOP=1 "$$MIGRATE_DATABASE_URL"

default: help

help:									## Show this help
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(firstword $(MAKEFILE_LIST)) | sort | awk 'BEGIN {FS = ":.*?## "}; {printf "\033[36m%-30s\033[0m %s\n", $$1, $$2}'

dev: admin-certs link-keys				## Start the services API on port 3100, the devices API on port 3101, the admin process on port 3102 with the dev certificates and link keys, and the docs site on port 3103
	@pnpm exec turbo run dev --continue

admin-certs: .certs/admin-server.pem .certs/kouadm/dev/client.pem	## Issue dev ML-DSA admin certificates and the default kouadm profile into .certs/ if missing

.certs/ca.pem:
	@$(KOUADM) certs ca .certs

.certs/admin-server.pem: .certs/ca.pem
	@$(KOUADM) certs server .certs localhost --days 3600

.certs/kouadm/dev/client.pem: .certs/ca.pem
	@$(KOUADM) --home .certs/kouadm operators add .certs dev --new-key --url https://localhost:3102 --no-link --days 3600
	@$(KOUADM) --home .certs/kouadm profiles use dev

link-keys: .certs/link-signing.key		## Generate the dev ML-DSA link signing key pair into .certs/ if missing

.certs/link-signing.key:
	@$(KOUADM) certs link-keys .certs

build:									## Build the binaries into bin/, the Node SDK into client/kourou-node/dist/ and the browser SDK into client/kourou-browser/dist/
	@pnpm exec turbo run go-workspace#build @kourou/client#build @kourou/browser#build

test:									## Run the tests
	@go test -race work

lint-check:								## Lint the Go code, type-check the Node and browser SDKs and check the other files with Biome, without writing fixes
	@golangci-lint run $(MODULES)
	@pnpm --filter @kourou/client --filter @kourou/browser exec tsc --noEmit
	@pnpm exec biome check

lint-apply:								## Lint the Go code and check the other files with Biome, writing fixes
	@golangci-lint run --fix $(MODULES)
	@pnpm exec biome check --write

fmt-check:								## Check formatting
	@test -z "$$(gofmt -l .)" || (gofmt -l . && exit 1)

fmt-apply:								## Format files
	@gofmt -w .

migrate-up: admin-certs					## Apply the pending migrations to MIGRATE_DATABASE_URL and register the dev operator
	@go run ./server/admin/cmd/admin migrate up
	@$(REGISTER_DEV_OPERATOR)

migrate-down:							## Revert the latest migration on MIGRATE_DATABASE_URL
	@go run ./server/admin/cmd/admin migrate down --yes

migrate-reset: admin-certs				## Revert every migration on MIGRATE_DATABASE_URL, reapply them and register the dev operator
	@go run ./server/admin/cmd/admin migrate reset --yes
	@$(REGISTER_DEV_OPERATOR)
