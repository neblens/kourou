# kourou

Kourou stores trained models and turns them into builds ready for embedded devices, self-hosted in the customer's own cloud.

- Read [docs/PRODUCT.md](docs/PRODUCT.md) for the problem, users, scope and non-goals.
- Read [docs/DOMAIN.md](docs/DOMAIN.md) for the concepts and their rules.
- Read [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) for the components and open technical choices.
- Features are pitches with Component `Kourou` in the Notion [Product backlog](https://app.notion.com/p/42be2309ac1c81bcb647e8f7e8593532), see the `shape-up-cards` skill.
- Go API and worker; Rust admin process, `kouadm` CLI and admin client; Python runners.
- The worker checks uploaded models in throwaway runners (Python containers it starts); the check runner and the ONNX Runtime export runner are wired.
- Clients are software calling with a service account, never people: there is no UI.
- An install needs only a Postgres database, one bucket or directory, a link key, the admin TLS certificates and a size-capped jobs volume, and serves one or many organisations, starting with a default one.
- Operators manage organisations and service accounts through the admin API, served by the admin process over post-quantum mutual TLS; the `kouadm` CLI wraps it and issues the admin certificates with `kouadm certs`, and storage limits are not built yet.
- Every byte passes through the API, and the storage is never reachable from outside.
- An uploaded model is hostile: only a runner with no network, secret or storage access opens it.
- One public edition under the Elastic License 2.0: a hosted offering is a separate app calling the admin API, see [common-architecture.md](.claude/rules/common-architecture.md).

## Practices

- Use the `ponytail` skill: the laziest solution that works (YAGNI, stdlib before dependencies, shortest correct diff).
- Read a package's docs with Context7 before using or configuring it, never from memory.

## Commands

- `make dev`: start the API on port 3100.
- `make admin`: start the admin process on port 3101 with dev certificates.
- `make build`: build the Go and Rust binaries into `bin/`.
- `make test`: run the Go and Rust tests (`go test ./<package>/...` for one Go package, `cargo test -p <crate>` for one crate).
- `make lint-apply` / `lint-check`: golangci-lint and clippy with/without writing fixes.
- `make fmt-apply` / `fmt-check`: gofmt and cargo fmt with/without writing fixes.
- `make migrate-up` / `migrate-down` / `migrate-reset`: apply pending sqlx migrations, revert the latest, or revert all and reapply, on `DATABASE_URL`, through the admin binary.
