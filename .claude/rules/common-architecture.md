# Architecture

## Components

- Components as in [docs/ARCHITECTURE.md](../../docs/ARCHITECTURE.md): the API and the worker in Go, the admin process, the `kouadm` CLI and its admin client in Rust, the runners in Python.
- The project moves to Rust one component at a time.
- The API serves every client request and streams every byte between clients and the storage, and an admin process serves the admin API.
- The worker claims export and check jobs from a Postgres table and starts one throwaway runner per job through a runner backend.
- Domain code depends on the `Repository`, `Storage` and `RunnerBackend` interfaces only, never on one implementation.
- Postgres is the only database, the storage drivers are S3-compatible and filesystem, and Docker and Kubernetes the first runner backends.
- The `local` runner backend, development only and with no isolation, is the one exception to the runner isolation below, and an install never sets it.
- A new storage driver or runner backend is built only when a customer asks for it.
- A runner gets its inputs from the worker and returns its outputs to it, with no network, no secret and no storage access.
- The admin process owns the Postgres schema as sqlx migrations in `server/common/driver/postgres/migrations`, and the Go `driver/postgres` owns the queries.
- Runners never touch Postgres or the storage.

## Edition

- One public edition under the Elastic License 2.0 (`LICENSE`).
- A hosted offering is a separate application calling the admin API, never code in this repo.
- A hosted offering's need lands here as a generic admin API feature an operator could use too.

## Layout

- A Go workspace (`go.work`): a `core/` module (`domain/<concept>/`) and under `server/` one module per service (`api/`, `worker/`) plus a `common/` module they share (`driver/postgres/`, `driver/storage/<driver>/`, `driver/runner/<backend>/`, `web/`).
- All server code lives under `server/`.
- A Cargo workspace (root `Cargo.toml`): `client/admin/` (the `kourou-admin` library, the admin API client), `client/kouadm/` (the `kouadm` CLI), `server/admin/` (the `kourou-admin-server` admin process) and `core/pqtls/` (the `kourou-pqtls` TLS policy crate).
- `core` stays stdlib only and never imports `server/`.
- A client crate never imports a server crate, except as a dev-dependency of its tests, and `kouadm` reaches the admin API only through `kourou-admin`.
- Each Go entrypoint lives under its module's `cmd/<binary>/`.
- No service module imports another.
- Add a new module to `go.work` only: the makefile and CI derive the module list from it.
- Runner code will live in `runners/`, never imported by Go.

## Decision records (ADR)

Record an ADR only for a strong architectural choice: one that shapes the whole system and is costly to reverse (e.g. how the worker starts runners, the job queue, the download link format).

- Never one per feature: a feature, even large, follows the architecture rather than deciding it.
- Skip it for choices that follow existing patterns, stay inside one package, or are cheap to change later.
- When in doubt, no ADR: a rule or code comment is enough.
- ADRs live in `docs/adr/`, are markdown, and are named `XXXX-kebab-title.md` with a zero-padded incrementing number.
- One decision per file.
