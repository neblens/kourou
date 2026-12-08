# Kourou

Kourou stores trained models and turns them into builds ready for embedded devices, self-hosted in the customer's own cloud.

- [docs/PRODUCT.md](docs/PRODUCT.md): the problem, users and scope.
- [docs/DOMAIN.md](docs/DOMAIN.md): models, versions, tags and their rules.
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): the API, the admin process and open technical choices.
- [docs/API.md](docs/API.md): the routes, headers and error shapes.
- [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md): how to run a real install.
- [Product backlog](https://app.notion.com/p/42be2309ac1c81bcb647e8f7e8593532) (Notion): the features, shaped as pitches.

## Start the API in the dev container

The dev container brings Go, golangci-lint, two Postgres servers (dev and test) and SeaweedFS as S3 storage.

1. Install Docker and the VS Code [Dev Containers](https://marketplace.visualstudio.com/items?itemName=ms-vscode-remote.remote-containers) extension.
2. Open the repository in VS Code and run **Dev Containers: Reopen in Container**.
3. In the container terminal, create the schema, then start the API:

   ```bash
   make migrate-up
   make dev
   ```

4. Check it answers: `curl -i http://localhost:3100/healthz`.

- After a change to `.devcontainer/`, run **Dev Containers: Rebuild Container** to pick it up.
- `make dev` and `make admin` connect as `kourou_api_login` and `kourou_admin_login`, which [postgres-init.sql](.devcontainer/postgres-init.sql) creates, while `make migrate-*` connects as the owner.
- The API refuses to start while a migration is pending, or when `LINK_KEY` is missing or under 32 characters.
- The admin process refuses to start while a migration is pending, or when a certificate has no ML-DSA key or a file is missing.

## Try the admin API

In a second terminal, start the admin process, which first issues dev ML-DSA certificates into `.certs/` with `kouadm certs` if missing:

```bash
make admin
```

curl and other OpenSSL clients never present an ML-DSA certificate, so they cannot call the admin API, see [ADR 0004](docs/adr/0004-admin-process-post-quantum-mtls.md).

Use the `kouadm` CLI instead, whose `dev` profile `make admin` writes to `.certs/kouadm/` and makes the default, where the dev container's `KOUADM_HOME` points:

```bash
go run ./client/cmd/kouadm organisations create acme
go run ./client/cmd/kouadm service-accounts create <org_id> pipeline
```

- `make build` also builds it as `bin/kouadm`.
- `organisations create` prints the organisation's ID, which `service-accounts create` takes.
- `service-accounts create` prints the service account's `key` as the last line of stdout, shown once.
- Use that key on the client routes described in [docs/API.md](docs/API.md).
- Run `kouadm help` for every command, and add `--json` to print JSON instead of a table.
- Outside the dev container, each profile is a folder of `KOUADM_HOME` (`kouadm` in the user config directory by default) holding `url`, `client.pem`, `client.key` and `ca.pem`.
- `kouadm profiles use <name>` makes a profile the default by writing its name to the `_default` file, and `--profile <name>` overrides it for one command.
- Go programs can call the admin API with the `client/admin` package.

## Run a real install

See [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md): requirements, configuration, database users, upgrades and admin certificates.

## Services

| Service                | URL                                                                              | Exposed outside the container |
| ---------------------- | -------------------------------------------------------------------------------- | ----------------------------- |
| API                    | http://localhost:3100                                                            | yes                           |
| Admin API              | https://localhost:3101, mutual TLS                                               | no                            |
| Dev database           | `postgres://kourou:kourou@postgres:5432/kourou` (owner, for `migrate`), `kourou_api_login` and `kourou_admin_login` with password `kourou` | no |
| Test and e2e databases | `postgres://kourou:kourou@postgres-test:5432/kourou_test` and `.../kourou_e2e`   | no                            |
| S3 storage (SeaweedFS) | http://localhost:3900, bucket `kourou`, key `kourou` / `kourou`                  | no                            |

- The connection settings are set as env vars in the container (`DATABASE_URL`, `S3_ENDPOINT`...), see [.devcontainer/compose.yaml](.devcontainer/compose.yaml).
- `DATABASE_URL` is the owner, for `make migrate-*`, and `make dev` and `make admin` pass `API_DATABASE_URL` and `ADMIN_DATABASE_URL` as `DATABASE_URL` instead.
- SeaweedFS shares the devcontainer network, with S3 on port 3900, never forwarded to the host.

## Commands

| Command          | What it does                              |
| ---------------- | ----------------------------------------- |
| `make dev`       | Start the API on port 3100.               |
| `make admin`     | Start the admin process on port 3101 with dev certificates. |
| `make migrate-up` | Apply the admin then the api pending migrations to `DATABASE_URL`. |
| `make migrate-down` | Revert the latest api then the latest admin migration. |
| `make migrate-reset` | Revert every admin and api migration on `DATABASE_URL` and reapply them. |
| `make build`     | Build the binaries, `kouadm` included, into `bin/`. |
| `make test`      | Run the tests.                            |
| `make lint-check` | Lint with golangci-lint.                 |
| `make fmt-apply` | Format with gofmt.                        |

Run `make` alone to list every command.

- A pre-commit hook formats and lints the staged Go files as staged, ignoring unstaged changes, re-staging what it fixed and blocking the commit on a remaining issue.
- The dev container enables it, and `git config core.hooksPath .githooks` enables it elsewhere.

## Layout

```
core/domain/                              domain packages, one per concept (model, organisation, serviceaccount), stdlib only
client/admin/                             admin API Go library, and cli/ the kouadm commands
client/cmd/kouadm/                        kouadm CLI entrypoint
server/api/                               API module: routes, and cmd/api entrypoint
server/admin/                             admin module: admin routes, and cmd/admin entrypoint
server/common/web/                        HTTP helpers shared by the API and the admin process
server/common/migrate/                    the migrate command each binary runs on its own schema
server/common/driver/postgres/            database driver: SQL queries
server/common/driver/postgres/migrations/ SQL migrations, one folder per schema
server/common/driver/storage/             storage drivers (s3, fs)
docs/                                     product, domain, architecture and deployment
```

## License

[Elastic License 2.0](LICENSE).
