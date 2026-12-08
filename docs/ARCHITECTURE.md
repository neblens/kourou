# Architecture (v1)

This describes the target the Notion [Product backlog](https://app.notion.com/p/42be2309ac1c81bcb647e8f7e8593532) sets.

Built so far: the API and the admin process with its `kouadm` CLI and Go library, with organisations, service accounts, model version storage, builds the client uploads for a version, model tags with their storage totals and model deletion (routes in [API.md](API.md)), the job queue with its `purge-files` jobs, the S3 and filesystem storage drivers, and the migrations the admin binary applies.

Nothing opens an uploaded file in cycle one: export and the model check, with the worker and the runners they needed, wait for a later cycle.

## Overview

```mermaid
flowchart LR
  operator[Operator, admin CLI] -- mutual TLS, ML-DSA certificate --> admin[Admin process]
  admin --> pg
  client[Clients] -- HTTPS, service account key --> api
  device[Devices, site relays] -- HTTPS, signed link --> api
  api --> pg[(Postgres)]
  api --> s3[(Storage)]
  api -- webhooks --> client
```

## Components

### API

- Go, `server/api/cmd/api`, stdlib `net/http`, port 3100 in development.
- The repository is a Go workspace (`go.work`): the `core/` module holds `domain/` and `pqtls/`, the admin TLS policy (stdlib only, so Go client libraries can depend on it), `client/` holds the admin API library and the `kouadm` CLI (the stdlib, `core` and cobra only, never `server/`), and `server/` holds every server module: `api/` and `admin/`, one per service, and `common/` with `driver/` and `web/` (shared HTTP helpers and the error-to-status table).
- No service module imports another.
- `api` serves the client routes over the domain interfaces, and `main` reads the environment variables, opens the drivers and passes them in.
- Answers `404` on `/admin/`, which only the admin process serves.
- Domain packages declare the `Repository` and `Storage` interfaces they need, and the drivers implement them, see [ADR 0001](adr/0001-database-and-storage-drivers.md).
- Authenticates each request by the calling service account's key, which belongs to one organisation and can be withdrawn at any time.
- Answers `401` with no detail to a refused key, so it learns nothing about what exists.
- Scopes every query by the service account's organisation, answering the same `404` for a missing resource and another organisation's.
- Streams every byte between clients and the storage, never loading a whole file in memory.
- Takes each version's archive and each build's file as one opaque file in byte-range chunks resumed from the last byte received, within its organisation's size cap, and never opens it.
- Checks the file's SHA-256 on arrival.
- Sweeps unfinished version and build uploads every 10 minutes, cancelling those past their lifetime, each instance skipping the uploads another one is cancelling.
- Drains the `purge-files` jobs.
- Signs links with `LINK_KEY`, derived into the signing key, so rotating it voids open links.
- Issues signed upload links valid for one file and one hour, signing the file's canonical path and expiry, and receives the raw file itself, so the storage stays private.
- Notifies subscribed service accounts by webhook when an upload completes, retrying for a while before dropping.
- Every notification carries the model's used storage: each version with its size, and the model's total.

### Admin process

- Go, `server/admin/cmd/admin`, serves the admin API under `/admin/` on `ADMIN_PORT`, `3101` by default, see [ADR 0004](adr/0004-admin-process-post-quantum-mtls.md).
- Reads only the database, archive cap and TLS settings, so it holds no storage credentials and no link key.
- Terminates TLS itself: TLS 1.3 only, key exchange limited to X25519MLKEM768, SecP256r1MLKEM768, SecP384r1MLKEM1024 and MLKEM1024.
- Requires a client certificate verified against `ADMIN_CLIENT_CA`, a PEM bundle of a CA or of the operators' self-signed client certificates.
- Every certificate of the client's chain, and the server's, must carry an ML-DSA key, and it refuses to start otherwise, or with an empty bundle, a missing file or a pending migration.
- A refused certificate, key exchange or version fails the handshake with no HTTP status, and a connection with no peer certificate reaching a handler gets an empty `401`.
- Has no `/healthz`, so probes use TCP.
- Has no CRL: revoke a certificate by removing it from the bundle, or rotating the CA, and restarting, since certificates are read at startup only.
- ML-DSA keys must be PKCS#8 seed-only, generated with `-provparam ml-dsa.output_formats=seed-only`.
- Clients must be Go 1.27 or later for now, since Go 1.27 servers leave ML-DSA out of `signature_algorithms_cert` (go.dev/issue/82536) and OpenSSL clients never present their certificate.
- Creates and lists organisations.
- Sets an organisation's storage limit in bytes, `-1` meaning unlimited, and returns its used and available storage.
- Registers, lists and withdraws an organisation's service accounts, returning a new service account key once, never again.
- The `kouadm` CLI (`client/cmd/kouadm`) calls the admin API for operators through the Go library `client/admin`, so it holds no logic of its own.
- The library enforces the server's TLS policy, shared through `core/pqtls`: TLS 1.3, an ML-KEM key exchange and an ML-DSA client certificate.
- It verifies the server against the profile's CA file and refuses a server chain holding a non ML-DSA key.
- The library refuses a URL that is not `https` or carries credentials, a query or a fragment, never follows a redirect and never retries.
- Each profile is a folder holding `url`, `client.pem`, `client.key` and `ca.pem`, and `--profile` picks one, else the profile named in the `_default` file.
- `profiles use <name>` writes that name to `_default`, so `_default` is never a profile name.
- The profile folders live in `KOUADM_HOME`, else `kouadm` in the user config directory, and the CLI alone reads them, on the operator's machine.
- It lists and creates organisations, sets an organisation's archive cap, and lists, creates and withdraws service accounts, printing tables or, with `--json`, the same fields as JSON.
- A withdrawn service account stays listed with its withdrawal date.
- `kouadm certs ca <dir>` issues the CA, `certs server <dir> <host>...` the admin server certificate for DNS names or IP addresses, and `certs profile <dir> <name> <url>` a profile with its client certificate, each valid 3650 days.
- Every key is a seed-only ML-DSA-65 key in a file of mode 0600, issued with the Go stdlib, and `certs` never overwrites an existing file or profile.
- The CA key must sit on the machine issuing profiles, and certificate renewal and revocation are not built yet.
- The library refuses an empty, `.` or `..` id before sending a request, so an id never reaches another route.
- Storage limit commands are not built yet.

### Job queue

- Jobs live in one Postgres `jobs` table, each with a kind, and a consumer claims only the kinds it handles with `FOR UPDATE SKIP LOCKED`, behind the `job.Queue` interface, see [ADR 0002](adr/0002-job-queue.md).
- The only kind today is `purge-files`, of at most 100 files of one organisation, enqueued when uploads are cancelled or a version or model is deleted, in the same transaction as the change that needs it.
- Removing files from the storage happens only in `purge-files` jobs, while the cancel or deletion clears their rows at once so storage totals drop immediately.
- Delivery is at least once: a claimed job holds a lease, and a consumer that dies lets the lease expire so another one retries the job.
- A failed job is retried after 10 seconds, doubling up to one hour, with no attempt limit, and keeps its last error.
- A job stopped by its consumer shutting down is released at once, without counting the attempt.
- Every job is idempotent, so a retry never fails on a file already removed.
- The API drains `purge-files` jobs every 5 seconds.
- A job carries its organisation from enqueue to claim, and its consumer processes it as that organisation.

### Postgres

- Holds organisations, service accounts, models, versions, builds, uploads, tags, subscriptions and jobs.
- `uploads` holds one row per file in progress, keyed by the version's or the build's id, with a `build_id` for a build.
- Root tables (service accounts, models, subscriptions, jobs) carry an `organisation_id`, and child tables reach it through their parent.
- Reached through pgx (`pgxpool`), only from the `driver/postgres` driver, which holds every SQL query and has no alternative.
- The Go code owns the schema and its migrations, embedded SQL files in `server/common/driver/postgres/migrations` applied by `admin migrate up|down|reset --yes`, which tracks them in the `schema_migrations` table, and the API and the admin serve command (`admin` with no arguments) refuse to start while one is pending.
- A migration is a `YYYYMMDDHHMMSS_name.up.sql` and `.down.sql` pair, applied in name order, each in its own transaction.
- The `init` migration creates the schema and seeds the `default` organisation in SQL with `uuidv7()`.
- The `drop_export_and_check` migration drops the profiles and builds tables, the versions' check columns and any queued `check-model` or `export-model` job.
- The `uploaded_builds` migration then creates the `builds` table for uploaded builds and keys `uploads` per file.
- Tag storage totals are summed at query time in one query per request, with no stored total and no background check.

### Storage

- Holds version and build files, a build's under `orgs/{org}/versions/{version}/build/{object}`.
- Either an S3-compatible backend (AWS S3, MinIO, Ceph, SeaweedFS), so customers self-host it, or a filesystem directory.
- `STORAGE_DRIVER` picks `s3` (default) or `fs`, through `storage.Open`.
- Reached through the `model.Storage` interface, implemented by the `driver/storage/s3` and `driver/storage/fs` drivers, another driver such as Azure Blob being built only when a customer asks.
- The `fs` driver suits small single-host installs: the `STORAGE_DIR` directory belongs to the API's user, since its files are readable by their owner only.
- The `fs` driver confines every key to the directory, writes each file to a temporary file then renames it, and leaves empty parent directories behind after a delete.
- The API creates the S3 bucket at startup if it is missing, and accepts one another instance just created.
- Reachable only from the API, never from outside.
- One bucket or directory for every organisation, each under its own key prefix, derived from the authenticated organisation, never from the request.

## Edition

- One public edition under the Elastic License 2.0, which forbids offering it to third parties as a hosted service.
- An install serves one or many organisations, which the operator creates: the first start creates a default one, so a single company never has to think about organisations.
- A hosted offering is a separate application calling the admin API.

## Configuration

An install needs one Postgres database (version 18 or later, for `uuidv7()`), one S3 bucket or one directory, a link key and the admin TLS certificates, nothing else.

| Variable               | What it sets                                 |
| ---------------------- | -------------------------------------------- |
| `DATABASE_URL`         | The Postgres database, read by every process |
| `STORAGE_DRIVER`       | The storage driver, `s3` by default or `fs`  |
| `STORAGE_DIR`          | The directory holding every file, required with `fs` |
| `S3_ENDPOINT`          | The S3-compatible endpoint, empty for AWS S3, only with `s3` |
| `S3_REGION`            | The bucket region, `us-east-1` by default, only with `s3` |
| `S3_BUCKET`            | The bucket holding every file, only with `s3` |
| `S3_ACCESS_KEY_ID`     | The storage access key, only with `s3`       |
| `S3_SECRET_ACCESS_KEY` | The storage secret key, only with `s3`       |
| `LINK_KEY`             | The API's key for signing links, at least 32 characters, so rotating it voids open links |
| `PORT`                 | The API port, `3100` by default              |
| `MAX_ARCHIVE_SIZE`     | The default cap in bytes on a version's archive and on each build file, `2147483648` by default, read by the API only |
| `ADMIN_PORT`           | The admin process's port, `3101` by default  |
| `ADMIN_TLS_CERT`       | The admin process's server certificate, with an ML-DSA key |
| `ADMIN_TLS_KEY`        | The admin process's server key, PKCS#8 seed-only |
| `ADMIN_CLIENT_CA`      | The admin process's PEM bundle of trusted client CAs or certificates, each with an ML-DSA key |
| `KOUADM_HOME`          | The `kouadm` CLI's folder of profile folders, `kouadm` in the user config directory by default, read by the CLI only |

## Deployment

- Production: Kubernetes through a Helm chart, and Docker Compose for small installs.
- Only the API is public; Postgres and the storage stay on a private network.
- The admin port's exposure is the operator's choice, and it should stay on a private network.
- Development: the devcontainer runs the Go toolchain, with Postgres and SeaweedFS as extra containers.
- Development: `postgres` hosts `kourou` (`DATABASE_URL`), `postgres-test` hosts `kourou_test` (`TEST_DATABASE_URL`) and `kourou_e2e` (`E2E_DATABASE_URL`).
- Development: SeaweedFS shares the devcontainer network, with S3 on port 3900, never forwarded to the host.

## Open questions

- How a later cycle checks and exports hostile models safely (runner isolation, see [ADR 0003](adr/0003-runner-jobs-volume.md)).
- Fixed limits: download link lifetime.

## Settled

- An unfinished upload's lifetime is chosen per upload, 24 hours by default and from 1 hour to 30 days.
- Received parts of unfinished uploads count toward used storage.
- A version is one opaque file, which Kourou never opens.
- The admin API is its own process over strict post-quantum mutual TLS, with no classical fallback, see [ADR 0004](adr/0004-admin-process-post-quantum-mtls.md).
