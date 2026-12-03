# Kourou

Kourou stores trained models and turns them into builds ready for embedded devices, self-hosted in the customer's own cloud.

- [docs/PRODUCT.md](docs/PRODUCT.md): the problem, users and scope.
- [docs/DOMAIN.md](docs/DOMAIN.md): models, versions, builds, profiles and their rules.
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): the API, the worker, the runners and open technical choices.
- [docs/API.md](docs/API.md): the routes, headers and error shapes.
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
- The API refuses to start while a migration is pending, or when `ADMIN_KEY` is missing or under 32 characters.

## Try the admin API

The dev container sets `ADMIN_KEY` for you.

```bash
ORG_ID=$(curl -s -X POST http://localhost:3100/admin/organisations \
  -H "Authorization: Bearer $ADMIN_KEY" -d '{"name":"acme"}' | jq -r .id)

curl -X POST http://localhost:3100/admin/organisations/$ORG_ID/service-accounts \
  -H "Authorization: Bearer $ADMIN_KEY" -d '{"name":"pipeline"}'
```

- The second answer holds the service account's `key`, shown once.
- Use that key on the client routes described in [docs/API.md](docs/API.md).

## Services

| Service                | URL                                                                              | Exposed outside the container |
| ---------------------- | -------------------------------------------------------------------------------- | ----------------------------- |
| API                    | http://localhost:3100                                                            | yes                           |
| Dev database           | `postgres://kourou:kourou@postgres:5432/kourou`                                  | no                            |
| Test and e2e databases | `postgres://kourou:kourou@postgres-test:5432/kourou_test` and `.../kourou_e2e`   | no                            |
| S3 storage (SeaweedFS) | http://localhost:3900, bucket `kourou`, key `kourou` / `kourou`                  | no                            |

- The connection settings are set as env vars in the container (`DATABASE_URL`, `S3_ENDPOINT`...), see [.devcontainer/compose.yaml](.devcontainer/compose.yaml).

## Commands

| Command          | What it does                              |
| ---------------- | ----------------------------------------- |
| `make dev`       | Start the API on port 3100.               |
| `make migrate-up` | Apply pending migrations to `DATABASE_URL`. |
| `make migrate-down` | Revert the latest migration.            |
| `make migrate-reset` | Revert every migration on `DATABASE_URL` and reapply them. |
| `make build`     | Build the binaries into `bin/`.           |
| `make test`      | Run the tests.                            |
| `make lint-check` | Lint with golangci-lint.                 |
| `make fmt-apply` | Format with gofmt.                        |

Run `make` alone to list every command.

## Layout

```
cmd/api/                         API entrypoint
cmd/migrate/                     migration entrypoint
api/                             the API's entry point and routes
domain/                          domain packages, one per concept (model, organisation, serviceaccount)
driver/postgres/                 database driver: SQL queries
driver/postgres/migrations/      SQL migrations
driver/s3/                       storage driver
docs/                            product, domain and architecture
```

## License

[Elastic License 2.0](LICENSE).
