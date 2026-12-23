# Codebase

This page explains how the repository's Go code is organized: what each module is for, what it may import and why, and where a new piece of code belongs. It assumes you have read the [architecture overview](../architecture/overview.md). Cutting a release is in [releasing.md](releasing.md).

## Modules

The repository is a Go workspace, and `go.work` lists its modules. They are split so that client code can be imported by other projects without pulling in any server code.

- **`core`**: the domain types and rules every other module shares, plus the policies a server and a client must apply alike, such as the admin TLS policy.
- **`client`**: the two Go libraries a client program imports, the API SDK and the admin library.
- **`cli`**: the `kourou` and `kouadm` command-line tools, built on the `client` libraries.
- **`server/api`**, **`server/devices`** and **`server/admin`**: the three services.
- **`server/common`**: what the services share, the database and storage drivers and the signed links above all.
- **`server/e2e`**: a test-only module whose tests run the services together, with the CLIs, against a real database and storage.

## Import rules

These rules keep the dependency graph pointing one way, from servers and clients towards `core`:

- `core` uses only the standard library and the OpenTelemetry API modules ([ADR 0005](../adr/0005-telemetry-opentelemetry.md)), and never imports `server/`, so any Go program can depend on it.
- `client` imports only the standard library and `core`, so a program importing the Go libraries pulls in no CLI dependency.
- `cli` imports only the standard library, `core`, `client` and cobra, never `server/`.
- `server/api`, `server/devices`, `server/admin` and `server/e2e` import `cli` only from their tests, which run each CLI's commands in-process against a real server.
- No service module imports another: `server/api`, `server/devices` and `server/admin` share code only through `server/common`, so each can be built, deployed and compromised alone. `server/e2e` alone imports them all, being test-only.
- Domain packages declare the `Repository` and `Storage` interfaces they need, and the drivers implement them; a domain package never imports a driver, so business rules stay independent of the database and the storage, see [ADR 0001](../adr/0001-database-and-storage-drivers.md).
- Only the Postgres driver talks to the database.

A new module is added to `go.work` only: the makefile and CI derive the module list from it. Because `go mod tidy` ignores `go.work`, each module keeps a `replace` directive to the workspace modules it requires.

Three pnpm packages live outside the Go workspace:

- **`docs`**: the public documentation site, an Astro Starlight project.
- **`client/kourou-node`**: the Node SDK, `@kourou/client`, which ports the Go API SDK one for one, with the same operations and client rules. It has no runtime dependency.
- **`client/kourou-browser`**: the browser SDK, `@kourou/browser`, which sends a file in chunks to a link the page's backend gets from the Node SDK. It ports the Node SDK's chunk loop rather than adding a third package to share it. Its one runtime dependency is `@noble/hashes`, since WebCrypto hashes only a whole buffer in memory and a build can weigh gigabytes.

The Helm chart for Kubernetes is in [charts/kourou](../../charts/kourou/).

## Licenses

The repository is under the [Elastic License 2.0](../../LICENSE.md), so nobody else can sell Kourou as a hosted service. `client` and `core` are under the MIT license instead: customers embed the SDKs in their own products, and the Go SDK imports `core`.

- Code moved from `server/` or `cli/` into `core` or `client` becomes MIT, and a published release cannot take that back.
- Each published Go module holds its own `LICENSE`, since Go adds the root file to a module only when it is named exactly `LICENSE`.
- Each npm package holds its own `LICENSE.md`, since pnpm would otherwise pack the root one.

## Conventions

These rules are not visible from any one file, but every change is expected to keep them:

- Reach for the standard library first, and add a dependency only with a maintainer's agreement, see [CONTRIBUTING.md](../../CONTRIBUTING.md#dependencies).
- A binary's `main` only reads environment variables into a config, opens the drivers they name, and calls the service. Nothing deeper reads the environment, except the OpenTelemetry SDK for its own `OTEL_*` variables, so every setting is visible in one place.
- An API path names a resource, never one of its fields: a resource is read with `GET` on its path and partly changed with `PATCH` on it, and a further path segment names a distinct resource, such as an upload or a collection of links, so every route reads the same way.
- Domain errors are sentinels, mapped to HTTP statuses in one shared place only, so a status never drifts between routes.
- A model file is streamed, never read whole into memory, since a build can weigh gigabytes.
- IDs are UUIDv7, generated in Go rather than by the database, except in migrations.

## Where new code goes

| You are adding...              | Put it in                                                                                         |
| ------------------------------ | ------------------------------------------------------------------------------------------------- |
| A business rule or domain type | `core`, in the package of its concept                                                             |
| An API route                   | `server/api`, or `server/devices` for a route a link opens                                        |
| An admin route                 | `server/admin`, with its method in the admin library and its command in `kouadm`                  |
| A query or a migration         | the Postgres driver in `server/common`, see [database.md](../architecture/database.md#migrations) |
| An SDK method or CLI command   | `client/kourou` and `client/kourou-node` for the SDK method, then `cli` for the `kourou` command  |
| An environment variable        | the binary's `main`, and `.devcontainer/compose.yaml` for its development value                   |

The Helm chart passes an operator's `env` map through to each process, so a new variable also goes in `charts/kourou/templates/` only if the chart must set it itself. The chart refuses a secret in that map by the end of its name, such as `_TOKEN`, and [chart-test.sh](../../.github/scripts/chart-test.sh) fails when a variable the docs site marks as secret escapes it.

## Tests

Tests exercise behavior through the real stack: HTTP endpoints are tested against the real handler, the real Postgres, the real S3 storage and the real OpenBao from the dev container, never mocks of them, so a test fails the way production would.

- Each test guards one business rule and is named after it, such as `TestUploadWithAWrongChecksumIsRefusedAsDamaged`.
- Cases that differ only by input collapse into one table-driven test.
- Each test owns the data it creates, and never relies on another test's rows or files.
- Each test removes the files it wrote when it ends, through its organization fixture, so the storage stays empty between runs.
- Tests write to their own bucket and fail rather than fall back to the development one, so a test that crashes never leaves files among development data.
- CI fails on any skipped test, so a test that needs Postgres or S3 must find them.
- The Compose file `kouadm` ships runs only in CI, on a real Docker the dev container lacks: the `compose` job walks an install's whole life through [compose-test.sh](../../.github/scripts/compose-test.sh).
- The Helm chart is tested only in CI too, since the dev container has neither Docker nor Helm: the `kubernetes` job renders it and checks what it refuses with [chart-test.sh](../../.github/scripts/chart-test.sh), then installs and upgrades it on a throwaway cluster with [kubernetes-test.sh](../../.github/scripts/kubernetes-test.sh).
- The `compose` and `kubernetes` jobs both run on the `install` output of [changed-areas.sh](../../.github/scripts/changed-areas.sh).
- CI skips the jobs a change cannot affect, such as the Go tests on a docs-only one, and runs them all when it cannot tell, since a skipped required check counts as passed.
- When a job starts to depend on a path it ignored, update [changed-areas.sh](../../.github/scripts/changed-areas.sh).

The Node SDK has its own suites in `client/kourou-node/test/`: one against a local HTTP server for the client rules, one against the real API. `server/e2e` runs both with `node --test` against the in-process API, so `make test` needs Node, and CI runs them again on Node 24, the oldest the package supports.

Run `make test` for everything, with the race detector as CI does, or `go test -race ./<package>/...` for one package.
