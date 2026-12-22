# kourou

Kourou stores trained models and turns them into builds ready for embedded devices, self-hosted in the customer's own cloud.

- Read [contributing/product/overview.md](contributing/product/overview.md) for the problem, users, scope, non-goals and edition.
- Read [contributing/architecture/overview.md](contributing/architecture/overview.md) for the processes, what each holds, and what is deliberately absent.
- Read [contributing/product/concepts.md](contributing/product/concepts.md) for the vocabulary.
- Read the page [contributing/README.md](contributing/README.md) names as the owner of what the task touches, and the [docs site](docs/) for every rule a client or an operator sees.

## Practices

- Use the `ponytail` skill: the laziest solution that works (YAGNI, stdlib before dependencies, shortest correct diff).
- Read a package's docs with Context7 before using or configuring it, never from memory.

## Commands

- `make dev`: start the services API on port 3100, the devices API on port 3101, the admin process on port 3102 with dev certificates and link keys, and the docs site on port 3103.
- `make build`: build the binaries into `bin/` and the Node and browser SDKs into `client/kourou-node/dist/` and `client/kourou-browser/dist/`.
- `make test`: run the Go tests with the race detector (`go test -race ./<package>/...` for one package).
- `make lint-apply` / `lint-check`: golangci-lint, the Node SDK type-check (`lint-check` only) and Biome (JSON, Markdown and TypeScript) with/without writing fixes.
- `make fmt-apply` / `fmt-check`: gofmt with/without writing fixes.
- `make migrate-up` / `migrate-down` / `migrate-reset`: apply pending migrations, revert the latest, or revert all and reapply, on `MIGRATE_DATABASE_URL`, through `admin migrate`.
