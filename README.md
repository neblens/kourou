# Kourou

Kourou stores trained models and turns them into builds ready for embedded devices, self-hosted in the customer's own cloud.

- [docs/PRODUCT.md](docs/PRODUCT.md): the problem, users and scope.
- [docs/DOMAIN.md](docs/DOMAIN.md): models, versions, builds, profiles and their rules.
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): the API, the worker, the runners and open technical choices.
- [docs/API.md](docs/API.md): the routes, headers and error shapes.
- [Product backlog](https://app.notion.com/p/42be2309ac1c81bcb647e8f7e8593532) (Notion): the features, shaped as pitches.

## Start the API in the dev container

The dev container brings Go, golangci-lint, Rust (with clippy and rustfmt), two Postgres servers (dev and test) and SeaweedFS as S3 storage.

1. Install Docker and the VS Code [Dev Containers](https://marketplace.visualstudio.com/items?itemName=ms-vscode-remote.remote-containers) extension.
2. Open the repository in VS Code and run **Dev Containers: Reopen in Container**.
3. In the container terminal, create the schema, then start the API:

   ```bash
   make migrate-up
   make dev
   ```

4. Check it answers: `curl -i http://localhost:3100/healthz`.

- After a change to `.devcontainer/`, run **Dev Containers: Rebuild Container** to pick it up.
- The API refuses to start while a migration is pending, or when `LINK_KEY` is missing or under 32 characters.
- The admin process refuses to start while a migration is pending, or when a certificate has no ML-DSA key or a file is missing.

## Try the admin API

In a second terminal, start the admin process, which first issues dev ML-DSA certificates into `.certs/` with `kouadm certs` if missing:

```bash
make admin
```

Only rustls-based clients are proven against it, see [ADR 0004](docs/adr/0004-admin-process-post-quantum-mtls.md).

Use the `kouadm` CLI, whose `dev` profile `make admin` writes to `.certs/kouadm/` and makes the default, where the dev container's `KOUADM_HOME` points:

```bash
cargo run -p kouadm -- organisations create acme
cargo run -p kouadm -- service-accounts create <org_id> pipeline
```

- `make build` also builds it as `bin/kouadm`.
- `organisations create` prints the organisation's ID, which `service-accounts create` takes.
- `service-accounts create` prints the service account's `key` as the last line of stdout, shown once.
- Use that key on the client routes described in [docs/API.md](docs/API.md).
- Run `kouadm help` for every command, and add `--json` to print JSON instead of a table.
- Outside the dev container, each profile is a folder of `KOUADM_HOME` (`kouadm` in the user config directory by default) holding `url`, `client.pem`, `client.key` and `ca.pem`.
- `kouadm profiles use <name>` makes a profile the default by writing its name to the `_default` file, and `--profile <name>` overrides it for one command.
- Rust programs can call the admin API with the `kourou-admin` crate (`client/admin`).

## Issue a real install's certificates

On a machine you trust, keeping the CA key there:

1. Issue the CA: `kouadm certs ca <dir>`.
2. Issue the admin server certificate: `kouadm certs server <dir> <dns_name>...`, then point `ADMIN_TLS_CERT`, `ADMIN_TLS_KEY` and `ADMIN_CLIENT_CA` at `<dir>/admin-server.pem`, `<dir>/admin-server.key` and `<dir>/ca.pem`.
3. Issue an operator's profile: `kouadm certs profile <dir> <name> <url>`, which writes it into `KOUADM_HOME`.

- The CA key must sit on the machine issuing profiles.
- Renewal and revocation are not built yet.
- `certs` never overwrites an existing file or profile.

## Services

| Service                | URL                                                                              | Exposed outside the container |
| ---------------------- | -------------------------------------------------------------------------------- | ----------------------------- |
| API                    | http://localhost:3100                                                            | yes                           |
| Admin API              | https://localhost:3101, mutual TLS                                               | no                            |
| Dev database           | `postgres://kourou:kourou@postgres:5432/kourou`                                  | no                            |
| Test and e2e databases | `postgres://kourou:kourou@postgres-test:5432/kourou_test` and `.../kourou_e2e`   | no                            |
| S3 storage (SeaweedFS) | http://localhost:3900, bucket `kourou`, key `kourou` / `kourou`                  | no                            |

- The connection settings are set as env vars in the container (`DATABASE_URL`, `S3_ENDPOINT`...), see [.devcontainer/compose.yaml](.devcontainer/compose.yaml).

## Commands

| Command          | What it does                              |
| ---------------- | ----------------------------------------- |
| `make dev`       | Start the API on port 3100.               |
| `make admin`     | Start the admin process on port 3101 with dev certificates, through `cargo run`. |
| `make migrate-up` | Apply pending migrations to `DATABASE_URL`, through the admin binary. |
| `make migrate-down` | Revert the latest migration.            |
| `make migrate-reset` | Revert every migration on `DATABASE_URL` and reapply them. |
| `make build`     | Build the Go and Rust binaries, `admin` and `kouadm` included, into `bin/`. |
| `make test`      | Run the Go and Rust tests.                |
| `make lint-check` | Lint with golangci-lint and clippy.      |
| `make fmt-apply` | Format with gofmt and cargo fmt.          |

Run `make` alone to list every command.

- A pre-commit hook in `.githooks/` runs `cargo fmt --check` and clippy when a commit stages Rust files.
- The dev container enables it, and elsewhere `git config core.hooksPath .githooks` does.

## Layout

```
core/domain/                              domain packages, one per concept (model, organisation, serviceaccount), stdlib only
core/pqtls/                               kourou-pqtls Rust crate: the post-quantum TLS policy, shared by the admin client and server
client/admin/                             kourou-admin Rust library, the admin API client
client/kouadm/                            kouadm Rust CLI
server/api/                               API module: routes, and cmd/api entrypoint
server/admin/                             kourou-admin-server Rust crate: admin routes, and the admin binary
server/worker/                            worker module: cmd/worker entrypoint
server/common/web/                        HTTP helpers shared by the API and the admin process
server/common/driver/postgres/            database driver: SQL queries
server/common/driver/postgres/migrations/ sqlx SQL migrations, applied by the admin binary
server/common/driver/storage/             storage drivers (s3, fs)
server/common/driver/runner/              runner backends (docker, local)
docs/                                     product, domain and architecture
```

## License

[Elastic License 2.0](LICENSE).
