# kourou

Kourou stores trained models and turns them into builds ready for embedded devices, self-hosted in the customer's own cloud.

- Read [docs/PRODUCT.md](docs/PRODUCT.md) for the problem, users, scope and non-goals.
- Read [docs/DOMAIN.md](docs/DOMAIN.md) for the concepts and their rules.
- Read [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the components and open technical choices.
- Read [docs/DEPLOYMENT.md](docs/DEPLOYMENT.md) for how to run a real install: configuration, database users, upgrades and certificates.
- Features are pitches with Component `Kourou` in the Notion [Product backlog](https://app.notion.com/p/42be2309ac1c81bcb647e8f7e8593532), see the `shape-up-cards` skill.
- Go API, admin process, and the `kourou` and `kouadm` CLIs.
- Cycle one has no worker and no runners: export and the model check wait for a later cycle.
- Clients are software calling with a service account, never people: there is no UI.
- An install needs only a Postgres database, one bucket or directory, a link key and the admin TLS certificates, and serves one or many organisations, starting with a default one.
- Operators manage organisations and service accounts through the admin API, served by the admin process over post-quantum mutual TLS; the `kouadm` CLI wraps it and issues the admin certificates with `kouadm certs`, and storage limits are not built yet.
- Every byte passes through the API, and the storage is never reachable from outside.
- An uploaded file is hostile: nothing in Kourou opens it.
- One public edition under the MIT license: a hosted offering is a separate app calling the admin API, see [common-architecture.md](.claude/rules/common-architecture.md).

## Practices

- Use the `ponytail` skill: the laziest solution that works (YAGNI, stdlib before dependencies, shortest correct diff).
- Read a package's docs with Context7 before using or configuring it, never from memory.

## Commands

- `make dev`: start the API on port 3100.
- `make admin`: start the admin process on port 3101 with dev certificates.
- `make build`: build the binaries into `bin/`.
- `make test`: run the Go tests (`go test ./<package>/...` for one package).
- `make lint-apply` / `lint-check`: golangci-lint with/without writing fixes.
- `make fmt-apply` / `fmt-check`: gofmt with/without writing fixes.
- `make migrate-up` / `migrate-down` / `migrate-reset`: apply pending migrations, revert the latest, or revert all and reapply, on `DATABASE_URL`, through each binary's `migrate` (admin and api).
