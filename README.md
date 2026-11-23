# Kourou

Kourou stores trained models and turns them into builds ready for embedded devices, self-hosted in the customer's own cloud.

- [docs/PRODUCT.md](docs/PRODUCT.md): the problem, users and scope.
- [docs/DOMAIN.md](docs/DOMAIN.md): models, versions, builds, profiles and their rules.
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): the API, the worker, the runners and open technical choices.
- [Kourou board](https://github.com/orgs/neblens/projects/2): the features, shaped as cards.

## Start the API in the dev container

The dev container brings Go, golangci-lint, two Postgres servers (dev and test) and SeaweedFS as S3 storage.

1. Install Docker and the VS Code [Dev Containers](https://marketplace.visualstudio.com/items?itemName=ms-vscode-remote.remote-containers) extension.
2. Open the repository in VS Code and run **Dev Containers: Reopen in Container**.
3. In the container terminal, start the API:

   ```bash
   make dev
   ```

4. Check it answers: `curl -i http://localhost:3100/healthz`.

- After a change to `.devcontainer/`, run **Dev Containers: Rebuild Container** to pick it up.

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
| `make build`     | Build the binaries into `bin/`.           |
| `make test`      | Run the tests.                            |
| `make lint-check` | Lint with golangci-lint.                 |
| `make fmt-apply` | Format with gofmt.                        |

Run `make` alone to list every command.

## Layout

```
ce/cmd/api/     API entrypoint
ce/             Go packages, one per domain concept
docs/           product, domain and architecture
```

## License

- Kourou is under the [Elastic License 2.0](ce/LICENSE).
