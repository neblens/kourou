# Development setup

This page gets a working Kourou running on your machine and explains how the dev container is laid out.

## Start the dev container

The dev container is Kourou's development environment: it brings the toolchain, Postgres, S3 storage and an OpenBao key service, so your machine needs only Docker and VS Code. Its definition in [.devcontainer/](../../.devcontainer/) is the reference for what it contains.

1. Install Docker and the VS Code [Dev Containers](https://marketplace.visualstudio.com/items?itemName=ms-vscode-remote.remote-containers) extension.
2. Open the repository in VS Code and run **Dev Containers: Reopen in Container**.
3. The first time the container starts, log in to GitHub with `gh auth login`.
4. In the container terminal, create the database schema, then start the API, the devices process, the admin process and the docs site together:

   ```bash
   make migrate-up
   make dev
   ```

5. Check that it answers:

   ```bash
   curl -i http://localhost:3100/healthz
   ```

   The services API listens on 3100, the devices API on 3101, the admin process on 3102, and the public docs site, served by the Astro dev server from [docs/](../../docs/), on http://localhost:3103.

After a change to `.devcontainer/`, run **Dev Containers: Rebuild Container** to pick it up.

In a container created before the docs site existed, run `pnpm install` once after pulling, so the `docs` workspace gets its packages.

If you use Claude Code, export `CONTEXT7_API_KEY` in your host shell profile before opening the container: `.mcp.json` sends it to the Context7 documentation server, whose lookups fail without it.

[`.mcp.json`](../../.mcp.json) also gives Claude Code a headless browser through the Playwright server, so it can check the docs site as a reader sees it. Its list of allowed sites keeps the agent on task but is no security boundary.

### When a process refuses to start

Each process checks its environment at startup and stops rather than run half-configured, naming the cause. The usual one is a pending migration: run `make migrate-up` after pulling new ones.

## Try the admin API

`make dev` already started the admin process beside the API. The first run issues development ML-DSA certificates and the development link key pair into `.certs/` with `kouadm certs`, and writes a `dev` profile for the `kouadm` CLI into `.certs/kouadm/`, which the container's `KOUADM_HOME` points to and which becomes the default profile. The admin process serves only registered operators, so `make migrate-up` and `make migrate-reset` also register the `dev` operator in the database, again harmlessly if it is already there.

You cannot call the admin API with curl: it accepts only post-quantum mutual TLS, and curl and other OpenSSL clients never present an ML-DSA certificate, see [security.md](../architecture/security.md#the-admin-api). Use `kouadm` instead:

```bash
go run ./cli/kouadm organizations create acme
go run ./cli/kouadm service-accounts create <org_id> pipeline
```

`organizations create` prints the organization's ID, which `service-accounts create` takes. `service-accounts create` prints the service account's key as the last line of its output, and shows it only once. Try it on the API:

```bash
curl -H "Authorization: Bearer <key>" http://localhost:3100/v1/models
```

The [developer docs](https://kourou.neblens.com/use/overview/) take it from there.

## How the dev container is laid out

Only the services, devices and docs site ports are forwarded to your host. The admin port, both Postgres servers, SeaweedFS and OpenBao stay on the container's network, as they would on a private network in a real install. Their addresses and credentials are development values set as environment variables in [.devcontainer/compose.yaml](../../.devcontainer/compose.yaml).

The dev database mirrors the four database users recommended for a real install, see [database.md](../architecture/database.md#roles): `make migrate-*` connects as the owner, while `make dev` connects with each process's own login, which [postgres-init.sql](../../.devcontainer/postgres-init.sql) creates. Running with the restricted logins locally catches a missing grant before it reaches an install.

OpenBao holds the development master key the same way: the key lives in a `kourou` namespace, as it would beside other tenants in an operator's OpenBao, and the API, the devices API and the tests each get their own token, allowed only what that caller needs. [openbao.hcl](../../.devcontainer/openbao.hcl) creates the tokens on the first start and unseals OpenBao on every start, so the key survives a rebuild. To start over with a fresh key, remove the `openbao` volume.

The policies of the API and the devices API, and the one `admin master-key rewrap` uses, are not in `openbao.hcl`: `make migrate-up` writes them, as it would for an operator, see [encryption at rest](../architecture/security.md#encryption-at-rest). It does so with the `kourou-admin` token, set as `MIGRATE_MASTER_KEY_*` in the compose file, which can write those policies and also rewraps. A new grant therefore needs no fresh volume: run `make migrate-up`. The test token can manage `test-*` policies and keys.

OpenBao creates its tokens only on a fresh volume, so a dev OpenBao that predates `kourou-admin` makes `make migrate-up` and the grant tests fail with 403. Remove the `openbao` volume once to fix it, knowing that this loses the dev master key, so the encrypted builds and subscription secrets you stored cannot be read again.

Run `make` to list every command, and `go test ./<package>/...` to test one package.

## Pre-commit hook

The dev container enables a pre-commit hook that formats and lints the files you stage, so CI rarely fails on style: gofmt and golangci-lint for Go, and Biome for the web formats it supports, such as JSON and Markdown. It refuses a commit when a file it would fix also has unstaged changes, since fixing it would sweep those changes into the commit.

## Next steps

- [codebase.md](codebase.md) maps the modules and where new code goes.
- [CONTRIBUTING.md](../../CONTRIBUTING.md) covers branches, commits and pull requests.
