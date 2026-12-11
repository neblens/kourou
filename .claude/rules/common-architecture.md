# Architecture

## Components

- Components as in [contributing/architecture/overview.md](../../contributing/architecture/overview.md): the API, the devices process and the admin process in Go.
- The API serves every client request, mints the signed links and streams every upload to the storage, a devices process serves the downloads those links open, and an admin process serves the admin API (ADR 0006).
- The devices process reads the storage with read-only credentials, holds only the link public key, and reads no table but the migration history.
- Cycle one has no worker and no runners: export and the model check, and the runner isolation they need, return in a later cycle (ADR 0003).
- Domain code depends on the `Repository` and `Storage` interfaces only, never on one implementation.
- Postgres is the only database, and the storage drivers are S3-compatible and filesystem.
- A new storage driver is built only when a customer asks for it.
- Admin tables live in schema `admin` and API tables in `api`.
- A migration creating a table or a function names its schema and grants it to the role using it, since new functions grant `PUBLIC` nothing.
- Never edit a migration the current feature did not create: add a new one, so every install upgrades in place.
- The API reaches admin data only through `SECURITY DEFINER` functions, and the devices process reaches both schemas only through them, under its own `kourou_devices` role.
- The Go code owns the Postgres schema, and every migration of both schemas lives in `server/common/driver/postgres/migrations`, one history applied only by `admin migrate`, so the API and the devices process have no `migrate`.
- No foreign key crosses the schemas, and each binary refuses to start while the history is pending or newer than it.

## Edition

- One public edition under the MIT license (`LICENSE.md`).
- A hosted offering is a separate application calling the admin API, never code in this repo.
- A hosted offering's need lands here as a generic admin API feature an operator could use too.

## Layout

- A Go workspace (`go.work`): a `core/` module (`domain/<concept>/`, `pqtls/` for the admin TLS policy, `devices/` for the devices URL rule the API and `kouadm` share, and `telemetry/` for the log and trace helpers), a `client/` module (the API SDK in `kourou/`, the admin library in `admin/`, and their shared HTTP code in `internal/rest/`), a `cli/` module (the `kourou` and `kouadm` binaries in `kourou/main.go` and `kouadm/main.go`, their commands in `kourou/cmd/` and `kouadm/cmd/`, importable only so the server end-to-end tests, `server/e2e` included, can call `Run` in-process, and shared CLI code in `internal/cmdline/`), and under `server/` one module per service (`api/`, `devices/`, `admin/`) plus a `common/` module they share (`driver/postgres/`, `driver/storage/<driver>/`, `links/`, `telemetry/`, `web/`) and a test-only `e2e/` module running them together.
- All server code lives under `server/`.
- `docs/` holds the public Astro Starlight site and `contributing/` the contributor docs, both outside the Go workspace.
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
- ADRs live in `contributing/adr/`, are markdown, and are named `XXXX-kebab-title.md` with a zero-padded incrementing number.
- One decision per file.
