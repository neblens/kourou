# kourou

Kourou stores trained models and turns them into builds ready for embedded devices, self-hosted in the customer's own cloud.

- Read [docs/PRODUCT.md](docs/PRODUCT.md) for the problem, users, scope and non-goals.
- Read [docs/DOMAIN.md](docs/DOMAIN.md) for the concepts and their rules.
- Read [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the components and open technical choices.
- Features are cards on the Kourou board (project `2` of the `neblens` org), see the `shape-up-cards` skill.
- The API and the worker are Go; runners are Python containers the worker starts, not built yet.
- Clients are registered systems, never people: there is no UI.
- An install needs only a Postgres database, one bucket and an admin key, and serves one or many organisations, starting with a default one.
- Operators manage organisations, storage limits and systems through the admin API, or the CLI that wraps it.
- Every byte passes through the API, and the storage is never reachable from outside.
- An uploaded model is hostile: only a runner with no network, secret or storage access opens it.
- Code in `ce/`, under the Elastic License 2.0, see [common-architecture.md](.claude/rules/common-architecture.md).

## Practices

- Use the `ponytail` skill: the laziest solution that works (YAGNI, stdlib before dependencies, shortest correct diff).
- Read a package's docs with Context7 before using or configuring it, never from memory.

## Commands

- `make dev`: start the API on port 3100.
- `make build`: build the binaries into `bin/`.
- `make test`: run the Go tests (`go test ./ce/<package>/...` for one package).
- `make lint-apply` / `lint-check`: golangci-lint with/without writing fixes.
- `make fmt-apply` / `fmt-check`: gofmt with/without writing fixes.
