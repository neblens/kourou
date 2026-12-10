# Architecture

## Components

- Components as in [docs/architecture/overview.md](../../docs/architecture/overview.md): the API, the devices process and the admin process in Go.
- The API serves every client request, mints the signed links and streams every upload to the storage, a devices process serves the downloads those links open, and an admin process serves the admin API (ADR 0006).
- The devices process reads the storage with read-only credentials, holds only the link public key, and reads no table.
- Cycle one has no worker and no runners: export and the model check, and the runner isolation they need, return in a later cycle (ADR 0003).
- Domain code depends on the `Repository` and `Storage` interfaces only, never on one implementation.
- Postgres is the only database, and the storage drivers are S3-compatible and filesystem.
- A new storage driver is built only when a customer asks for it.
- Admin tables live in schema `admin` and API tables in `api`.
- A migration creating a table or a function names its schema and grants it to the role using it, since new functions grant `PUBLIC` nothing.
- Never edit a migration the current feature did not create: add a new one, so every install upgrades in place.
- The API reaches admin data only through `SECURITY DEFINER` functions, and the devices process reaches both schemas only through them, under its own `kourou_devices` role.
- The Go code owns the Postgres schema, and each schema has its own migrations in `server/common/driver/postgres/migrations/<schema>`, applied only by its service's binary (`api migrate`, `admin migrate`), and the devices process has no schema and no `migrate`.
- No foreign key crosses the schemas, and each binary refuses to start until the other schema holds the contract it calls.
- `admin.authenticate` is the first contract between them: change it only by adding columns, so the previous API still reads it.
- `admin.download_limit` is the second, how the devices process reads an organisation's monthly download limit: change it only by adding a new function.
- `api.used_storage` and `api.downloaded_bytes` are the admin process's only ways into the `api` schema: change each only by adding a new function.
- `admin.service_account_active` is how the API and the devices process check a link's service account is not withdrawn: change it only by adding a new function.
- `api.download_file` and `api.add_downloaded_bytes` are the devices process's only ways into the `api` schema, how it finds a build's file and records the bytes it served: change each only by adding a new function.

## Edition

- One public edition under the MIT license (`LICENSE.md`).
- A hosted offering is a separate application calling the admin API, never code in this repo.
- A hosted offering's need lands here as a generic admin API feature an operator could use too.

## Layout

- A Go workspace (`go.work`): a `core/` module (`domain/<concept>/`, `pqtls/` for the admin TLS policy, and `telemetry/` for the log and trace helpers), a `client/` module (the API SDK in `kourou/`, the admin library in `admin/`, and their shared HTTP code in `internal/rest/`), a `cli/` module (the `kourou` and `kouadm` binaries in `kourou/main.go` and `kouadm/main.go`, their commands in `kourou/cmd/` and `kouadm/cmd/`, importable only so the server end-to-end tests, `server/e2e` included, can call `Run` in-process, and shared CLI code in `internal/cmdline/`), and under `server/` one module per service (`api/`, `devices/`, `admin/`) plus a `common/` module they share (`driver/postgres/`, `driver/storage/<driver>/`, `links/`, `migrate/`, `telemetry/`, `web/`) and a test-only `e2e/` module running them together.
- All server code lives under `server/`.
- `core` stays stdlib only, except the OpenTelemetry API modules (ADR 0005), and never imports `server/`, so Go client libraries in this repo can depend on it.
- `client` imports only the stdlib and `core` (and what it brings), so the Go SDKs pull no CLI dependency.
- `cli` imports only the stdlib, `core`, `client` and cobra, never `server/`.
- Each binary's `main` package sits in a directory named after the binary, since `go build -o bin/ work` names the binary after it.
- No service module imports another, except `server/e2e`, which is test-only.
- Add a new module to `go.work` only: the makefile and CI derive the module list from it.

## Decision records (ADR)

Record an ADR only for a strong architectural choice: one that shapes the whole system and is costly to reverse (e.g. how the worker starts runners, the job queue, the download link format).

- Never one per feature: a feature, even large, follows the architecture rather than deciding it.
- Skip it for choices that follow existing patterns, stay inside one package, or are cheap to change later.
- When in doubt, no ADR: a rule or code comment is enough.
- ADRs live in `docs/adr/`, are markdown, and are named `XXXX-kebab-title.md` with a zero-padded incrementing number.
- One decision per file.
