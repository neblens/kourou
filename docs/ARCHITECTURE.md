# Architecture (v1)

This describes the target the Notion [Product backlog](https://app.notion.com/p/42be2309ac1c81bcb647e8f7e8593532) sets, and [DEPLOYMENT.md](DEPLOYMENT.md) how to run it.

Built so far: the API with its Go SDK and `kourou` CLI, the admin process with its `kouadm` CLI and Go library, with organisations, service accounts, model versions that gather the builds the client uploads, model tags with their storage totals and model deletion (routes in [API.md](API.md)), the job queue with its `purge-files` jobs, the S3 and filesystem storage drivers, and the migrations each binary applies to its own schema.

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
- The repository is a Go workspace (`go.work`): the `core/` module holds `domain/` and `pqtls/`, the admin TLS policy (stdlib only, so Go client libraries can depend on it), `client/` holds the API SDK, the admin API library and the `kourou` and `kouadm` CLIs (the stdlib, `core` and cobra only, never `server/`), and `server/` holds every server module: `api/` and `admin/`, one per service, and `common/` with `driver/`, `migrate/` (the `migrate` command both binaries carry) and `web/` (shared HTTP helpers and the error-to-status table).
- No service module imports another.
- `api` serves the client routes over the domain interfaces, and `main` reads the environment variables, opens the drivers and passes them in.
- Answers `404` on `/admin/`, which only the admin process serves.
- Domain packages declare the `Repository` and `Storage` interfaces they need, and the drivers implement them, see [ADR 0001](adr/0001-database-and-storage-drivers.md).
- Authenticates each request by the calling service account's key, which belongs to one organisation and can be withdrawn at any time.
- Authenticates through `admin.authenticate`, which returns the account and its organisation's cap, and holds no privilege on the `admin` tables.
- Answers `401` with no detail to a refused key, so it learns nothing about what exists.
- Scopes every query by the service account's organisation, answering the same `404` for a missing resource and another organisation's.
- Streams every byte between clients and the storage, never loading a whole file in memory.
- Takes each build's file as one opaque file in byte-range chunks resumed from the last byte received, within its organisation's size cap, and never opens it.
- Checks the file's SHA-256 on arrival.
- Sweeps unfinished build uploads every 10 minutes, cancelling those past their lifetime, each instance skipping the uploads another one is cancelling.
- Drains the `purge-files` jobs.
- Signs links with `LINK_KEY`, derived into the signing key, so rotating it voids open links.
- Issues signed upload links valid for one file and one hour, signing the file's canonical path and expiry, and receives the raw file itself, so the storage stays private.
- The Go SDK `client/kourou` calls every client route with a service account key, sharing its HTTP code with `client/admin` through `client/internal/rest`.
- It refuses a URL that is not `https`, except `http` to `localhost`, `127.0.0.1` or `::1`, a key that is not `kou_` and 64 hex characters, and never follows a redirect, so the key never reaches another host.
- It sends the key on every route except the signed upload link.
- It uploads a build in chunks of the smallest size the API accepts, resuming from the `Range` the API answers, or from `GET .../upload` after a dropped connection, a `5xx`, a `409` or an expired link.
- It waits 1 s, then 2 s, or `Retry-After` if longer, between attempts, and gives up after 3 attempts with no progress.
- Any other error, such as an untrusted certificate or a chunk answered without its `Range`, fails at once.
- It refuses a file holding fewer bytes than its declared size before starting the build.
- A failed upload returns its build id, so a later run resumes or cancels it, and so does a start refused because the same build is still uploading.
- A download fails at its end when the bytes do not match `Kourou-Sha256`, or `Content-Length` when the answer carries one.
- Notifies subscribed service accounts by webhook when an upload completes, retrying for a while before dropping.
- Every notification carries the model's used storage: each build with its size, and the model's total.
- The `kourou` CLI (`client/cmd/kourou`) calls the client routes through the SDK `client/kourou`, so it holds no logic of its own, and shares its argument, output and profile helpers with `kouadm` in `client/internal/cmdline`.
- Each profile is a folder holding `url` and `key`, and `--profile` picks one, else the profile named in the `_default` file.
- The profile folders live in `KOUROU_HOME`, else `kourou` in the user config directory, and the CLI alone reads them.
- `profiles add <name> <url>` reads the service account key from the first line of a piped stdin, refusing a terminal, never from an argument, and never overwrites an existing profile.
- A cut upload prints the shell-quoted `builds resume` and `builds cancel` commands for its build on stderr, unless the API answers that the build is gone.
- `builds download <path>` refuses an existing file, and creates the file only once its size and SHA-256 match.
- It prints tables or, with `--json`, JSON, and fails with the API's reason and exit code 1 when the API refuses.

### Admin process

- Go, `server/admin/cmd/admin`, serves the admin API under `/admin/` on `ADMIN_PORT`, `3101` by default, see [ADR 0004](adr/0004-admin-process-post-quantum-mtls.md).
- Reads only the database, build file size cap and TLS settings, so it holds no storage credentials and no link key.
- Reads only the `admin` schema.
- Terminates TLS itself: TLS 1.3 only, key exchange limited to X25519MLKEM768, SecP256r1MLKEM768, SecP384r1MLKEM1024 and MLKEM1024.
- Requires a client certificate verified against `ADMIN_CLIENT_CA`, a PEM bundle of a CA or of the operators' self-signed client certificates.
- Every certificate of the client's chain, and the server's, must carry an ML-DSA key, and it refuses to start otherwise, or with an empty bundle, a missing file or a pending migration.
- A refused certificate, key exchange or version fails the handshake with no HTTP status, and a connection with no peer certificate reaching a handler gets an empty `401`.
- Has no `/healthz` and no CRL, and reads certificates at startup only, see [DEPLOYMENT.md](DEPLOYMENT.md).
- ML-DSA keys must be PKCS#8 seed-only.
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
- It lists and creates organisations, sets an organisation's build file size cap, and lists, creates and withdraws service accounts, printing tables or, with `--json`, the same fields as JSON.
- A withdrawn service account stays listed with its withdrawal date.
- `kouadm certs ca <dir>` issues the CA, `certs server <dir> <host>...` the admin server certificate for DNS names or IP addresses, and `certs profile <dir> <name> <url>` a profile with its client certificate, each valid 3650 days.
- Every key is a seed-only ML-DSA-65 key in a file of mode 0600, issued with the Go stdlib, and `certs` never overwrites an existing file or profile.
- Certificate renewal and revocation are not built yet.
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
- `uploads` holds one row per build file in progress, keyed by the build's id.
- A model's name is unique per organisation through a stored slug, and a version's name per model through a unique index on its lowercased name.
- Root tables (service accounts, models, subscriptions, jobs) carry an `organisation_id`, and child tables reach it through their parent.
- Reached through pgx (`pgxpool`), only from the `driver/postgres` driver, which holds every SQL query and has no alternative.
- Two schemas, so a compromised API cannot touch credentials or caps and a compromised admin process cannot touch models: `admin` holds `organisations` and `service_accounts`, and `api` holds `models`, `model_tags`, `versions`, `uploads`, `builds` and `jobs`.
- Each schema has its own migrations, embedded SQL files in `server/common/driver/postgres/migrations/<schema>`, so the API and the admin process upgrade without each other.
- Each binary applies only its own with `migrate up|down|reset --yes` (`api migrate`, `admin migrate`), tracked in `<schema>.schema_migrations`, and its serve command refuses to start while one of its own is pending.
- A migration is a `YYYYMMDDHHMMSS_name.up.sql` and `.down.sql` pair, applied in name order, each in its own transaction.
- No foreign key crosses the schemas: `api` tables keep the `organisation_id` that `admin.authenticate` returned, and organisations are never deleted.
- The admin `init` migration creates the admin tables, seeds the `default` organisation in SQL with `uuidv7()`, and creates `admin.authenticate(key_hash)`.
- `admin.authenticate` is a `SECURITY DEFINER` function returning an active account with its organisation's cap, and the only thing `kourou_api` may run in `admin`.
- It is the one contract between the two services: change it only by adding a new function, so neither side waits for the other.
- Each `init` creates the `NOLOGIN` role it grants to if missing (`kourou_admin` and `kourou_api` for admin, `kourou_api` for api), with DML on its own schema's tables and `SELECT` on its `schema_migrations` only.
- Each `init` revokes the owner's default `EXECUTE` on new functions from `PUBLIC`, so a function runs only for the roles a migration grants it to.
- Down migrations keep the roles and the schemas, which hold `schema_migrations`.
- The pool sets `search_path` to `api, admin`, so the SQL stays unqualified, and the API and the admin process switch to their role when they connect, while `migrate` stays the owner.
- Three database users are recommended, never checked, see [DEPLOYMENT.md](DEPLOYMENT.md#database-users).
- Tag storage totals are summed at query time in one query per request, with no stored total and no background check.

### Storage

- Holds build files, each under `orgs/{org}/versions/{version}/build/{object}`.
- Either an S3-compatible backend (AWS S3, MinIO, Ceph, SeaweedFS), so customers self-host it, or a filesystem directory.
- `STORAGE_DRIVER` picks `s3` (default) or `fs`, through `storage.Open`.
- Reached through the `model.Storage` interface, implemented by the `driver/storage/s3` and `driver/storage/fs` drivers, another driver such as Azure Blob being built only when a customer asks.
- The `fs` driver writes files readable by their owner only.
- The `fs` driver confines every key to the directory, writes each file to a temporary file then renames it, and leaves empty parent directories behind after a delete.
- The API creates the S3 bucket at startup if it is missing, and accepts one another instance just created.
- Reachable only from the API, never from outside.
- One bucket or directory for every organisation, each under its own key prefix, derived from the authenticated organisation, never from the request.

## Edition

- One public edition under the MIT license.
- An install serves one or many organisations, which the operator creates: the first start creates a default one, so a single company never has to think about organisations.
- A hosted offering is a separate application calling the admin API.

## Open questions

- How a later cycle checks and exports hostile models safely (runner isolation, see [ADR 0003](adr/0003-runner-jobs-volume.md)).
- Fixed limits: download link lifetime.

## Settled

- An unfinished upload's lifetime is chosen per upload, 24 hours by default and from 1 hour to 30 days.
- Received parts of unfinished uploads count toward used storage.
- A build is one opaque file, which Kourou never opens.
- The admin API is its own process over strict post-quantum mutual TLS, with no classical fallback, see [ADR 0004](adr/0004-admin-process-post-quantum-mtls.md).
