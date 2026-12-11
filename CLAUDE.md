# kourou

Kourou stores trained models and turns them into builds ready for embedded devices, self-hosted in the customer's own cloud.

- Read [contributing/product/overview.md](contributing/product/overview.md) for the problem, users, scope and non-goals.
- Read [contributing/product/concepts.md](contributing/product/concepts.md) for the concepts and their rules.
- Read the page [contributing/README.md](contributing/README.md) names as the owner of what the task touches.
- Go services API, devices API, admin process, and the `kourou` and `kouadm` CLIs.
- Cycle one has no worker and no runners: export and the model check wait for a later cycle.
- Clients are software calling with a service account, never people: there is no UI.
- An install needs only a Postgres database, one bucket or directory, a link key pair and the admin TLS certificates, and serves one or many organizations, starting with a default one.
- Operators manage organizations, their storage limits and service accounts through the admin API, served by the admin process over post-quantum mutual TLS; the `kouadm` CLI wraps it and issues the admin certificates with `kouadm certs`.
- Every byte passes through the services or devices API, and the storage is never reachable from outside.
- An uploaded file is hostile: nothing in Kourou opens it.
- One public edition under the MIT license: a hosted offering is a separate app calling the admin API, see [common-architecture.md](.claude/rules/common-architecture.md).

## Practices

- Use the `ponytail` skill: the laziest solution that works (YAGNI, stdlib before dependencies, shortest correct diff).
- Read a package's docs with Context7 before using or configuring it, never from memory.

## Commands

- `make dev`: start the services API on port 3100, the devices API on port 3101, the admin process on port 3102 with dev certificates and link keys, and the docs site on port 3103.
- `make build`: build the binaries into `bin/`.
- `make test`: run the Go tests (`go test ./<package>/...` for one package).
- `make lint-apply` / `lint-check`: golangci-lint and Biome (JSON and Markdown) with/without writing fixes.
- `make fmt-apply` / `fmt-check`: gofmt with/without writing fixes.
- `make migrate-up` / `migrate-down` / `migrate-reset`: apply pending migrations, revert the latest, or revert all and reapply, on `MIGRATE_DATABASE_URL`, through `admin migrate`.
