# Architecture (v1)

This holds the components, how they connect and their technical choices, and [DEPLOYMENT.md](DEPLOYMENT.md) how to run them.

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
  api -- signed webhooks --> client
```

## Layout

- The Go workspace's modules and import rules are in [common-architecture.md](../.claude/rules/common-architecture.md#layout).

## Components

### API

- Go, `server/api/cmd/api`, stdlib `net/http`, port 3100 in development.
- `api` serves the client routes in [API.md](API.md) over the domain interfaces, and `main` reads the environment variables, opens the drivers and passes them in.
- Answers `404` on `/admin/`, which only the admin process serves.
- Domain packages declare the `Repository` and `Storage` interfaces they need, and the drivers implement them, see [ADR 0001](adr/0001-database-and-storage-drivers.md).
- Authenticates through `admin.authenticate`, which returns the account and its organisation's cap and storage limit, and holds no privilege on the `admin` tables.
- Streams every byte between clients and the storage, never loading a whole file in memory.
- Sweeps unfinished build uploads every 10 minutes, cancelling those past their lifetime, each instance skipping the uploads another one is cancelling.
- Drains the `purge-files` jobs.
- Signs each upload link's canonical file path and expiry with a key derived from `LINK_KEY`, so rotating it voids open links.
- Signs each download link's file path, organisation and expiry with a second key derived from `LINK_KEY`, so an upload link never opens a download.
- Streams a download from the storage by byte range, for a key or a link, so a device resumes without rereading the file.
- Cuts a download that accepts no bytes for a minute, so a vanished device frees its connection and its storage reader.
- Receives the raw file itself, so the storage stays private.
- Limits request rates in memory, per instance: an IP limiter before authentication, and an endpoint limiter per service account after it, answering `429` with `Retry-After`, see [API.md](API.md#rate-limits).
- Notifies an organisation's subscribers by signed webhook when a build is stored, through `notify-upload` jobs, see Job queue and [API.md](API.md#deliveries).
- Refuses at connect time a webhook destination on any non-public address, an IPv4 address embedded in NAT64 or 6to4 included, which also stops DNS rebinding and cloud metadata access, unless `WEBHOOK_ALLOWED_CIDRS` opens its range.

### Admin process

- Go, `server/admin/cmd/admin`, serves the admin API under `/admin/` on `ADMIN_PORT`, `3101` by default.
- Terminates strict post-quantum mutual TLS itself, with no classical fallback, see [ADR 0004](adr/0004-admin-process-post-quantum-mtls.md).
- Reads only the database, build file size cap and TLS settings, so it holds no storage credentials and no link key.
- Reads only the `admin` schema, plus each organisation's used storage through `api.used_storage`.
- Limits request rates in memory per client certificate, after the certificate check.
- Refuses to start without an ML-DSA key on every certificate, or with an empty client bundle, a missing file or a pending migration.
- Has no `/healthz` and no CRL, and reads certificates at startup only, see [DEPLOYMENT.md](DEPLOYMENT.md).

### Clients

- The Go SDK `client/kourou` and the admin library `client/admin` share their HTTP code in `client/internal/rest`, and the `kourou` and `kouadm` CLIs wrap them with no logic of their own, sharing `client/internal/cmdline`.
- Both libraries refuse a URL that could leak a credential and never follow a redirect: the SDK takes `https`, or `http` to a loopback address only, and sends the key on every route but the signed upload link.
- Both refuse an empty, `.` or `..` id before sending, so an id never reaches another route.
- The SDK uploads in chunks of the smallest size the API accepts, resuming from the `Range` the API answers, or from `GET .../upload` after a dropped connection, a `5xx`, a `409` or an expired link.
- It waits 1 s, then 2 s, or `Retry-After` if longer, gives up after 3 attempts with no progress, and fails at once on any other error, such as an untrusted certificate or a chunk answered without its `Range`.
- Both libraries wait `Retry-After`, 1 s when missing, and retry a `429` up to 3 times before returning it, chunks and downloads included, and cancelling the context stops the wait.
- A `429` asking to wait over a minute is returned at once, so a CLI call never hangs silently.
- The admin library enforces the admin TLS policy from `core/pqtls`, verifying the server against the profile's CA, and retries nothing else.
- Each CLI reads its profile folders alone, and `_default` names the default profile, so it is never a profile name.
- End users' guides are [user/api-cli.md](user/api-cli.md), [user/api-go.md](user/api-go.md), [user/admin-cli.md](user/admin-cli.md) and [user/admin-go.md](user/admin-go.md).

### Job queue

- Jobs live in one Postgres `jobs` table, each with a kind, and a consumer claims only the kinds it handles with `FOR UPDATE SKIP LOCKED`, at most 2 of one kind and organisation at once, behind the `job.Queue` interface, see [ADR 0002](adr/0002-job-queue.md).
- The kinds are `purge-files` and `notify-upload`.
- A `purge-files` job holds at most 100 files of one organisation, enqueued when uploads are cancelled or a version or model is deleted, in the same transaction as the change that needs it.
- A `notify-upload` job is one delivery of one event to one subscription, enqueued in the same transaction as the build's store but in a savepoint, so a failure to enqueue is logged and never fails the store, retried on its own schedule ending 24 hours after the event, and dropped when that last retry fails or its subscription is deleted.
- A drop after the last retry is logged as a "job dropped" warning, see Observability.
- A subscription with 100 `notify-upload` jobs pending gets no new one until it drains, and the API logs a warning naming it.
- Removing files from the storage happens only in `purge-files` jobs, while the cancel or deletion clears their rows at once so storage totals drop immediately.
- Delivery is at least once: a claimed job holds a lease, and a consumer that dies lets the lease expire so another one retries the job.
- A failed job is retried after 10 seconds, doubling up to one day, with no attempt limit, and keeps its last error, unless its handler names its own delay or gives up, which removes it.
- A job stopped by its consumer shutting down is released at once, without counting the attempt.
- Every job is idempotent, so a retry never fails on a file already removed.
- The API drains `purge-files` jobs every 5 seconds.
- It drains `notify-upload` jobs with 8 loops apart from the purge loop, so a dead subscriber delays neither purges nor, with the per-organisation limit, other organisations.
- A job carries its organisation from enqueue to claim, and its consumer processes it as that organisation.

### Observability

- Every process logs and traces through OpenTelemetry, with providers injected, see [ADR 0005](adr/0005-telemetry-opentelemetry.md).
- Every request but `GET` or `HEAD /healthz` is traced and logged as one `request` record with its method, route template, status, bytes, duration and IP.
- The API adds the organisation and service account to it, and the admin process the client certificate's subject.
- A `401` gets a record without caller identity, and a `429` from the IP limiter is still traced and logged, without a route.
- A `5xx` records its error on the span and in a `request failed` record.
- Every response carries a `traceresponse` header, whose trace ID a client quotes as its request ID.
- A notification dropped after its last retry is logged as a "job dropped" warning with its organisation and attempts, and an error naming its subscription and event.
- Never exported: query strings, the `Authorization` header, bodies, configuration, and a subscription's URL or secret.
- The API never adopts a client's `traceparent` as the trace's parent, only links it, and the admin process does adopt it.
- Logs go to standard output by default and traces nowhere, and `OTEL_*` variables send either to a collector, see [DEPLOYMENT.md](DEPLOYMENT.md#configuration).

### Postgres

- Holds organisations, service accounts, models, versions, builds, uploads, tags and jobs.
- `uploads` holds one row per build file in progress, keyed by the build's id.
- A model's name is unique per organisation through a stored slug, and a version's name per model through a unique index on its lowercased name.
- Root tables (service accounts, models, jobs) carry an `organisation_id`, and child tables reach it through their parent.
- Reached through pgx (`pgxpool`), only from the `driver/postgres` driver, which holds every SQL query and has no alternative.
- Two schemas, so a compromised API cannot touch credentials or caps and a compromised admin process cannot touch models: `admin` holds `organisations` and `service_accounts`, and `api` holds `models`, `model_tags`, `tag_limits`, `versions`, `uploads`, `builds`, `subscriptions` and `jobs`.
- Each schema has its own migrations, embedded SQL files in `server/common/driver/postgres/migrations/<schema>`, so the API and the admin process upgrade without each other.
- Each binary applies only its own with `migrate up|down|reset --yes` (`api migrate`, `admin migrate`), tracked in `<schema>.schema_migrations`, and its serve command refuses to start while one of its own is pending.
- A migration is a `YYYYMMDDHHMMSS_name.up.sql` and `.down.sql` pair, applied in name order, each in its own transaction.
- No foreign key crosses the schemas: `api` tables keep the `organisation_id` that `admin.authenticate` returned, and organisations are never deleted.
- The admin `init` migration creates the admin tables, seeds the `default` organisation in SQL with `uuidv7()`, and creates `admin.authenticate(key_hash)`.
- The admin `storage_limit` migration adds each organisation's storage limit and recreates `admin.authenticate` to return it too.
- `admin.authenticate` is a `SECURITY DEFINER` function returning an active account with its organisation's cap and storage limit, and the only thing `kourou_api` may run in `admin`.
- It is the first of two contracts between the services: change it only by adding columns, so the previous API still reads it.
- The second is `api.used_storage(organisation_id)`, a `SECURITY DEFINER` function over the view `api.build_usage`, which holds the one rule counting used storage.
- It is the only thing `kourou_admin` may run in `api`: change it only by adding a new function.
- Each serve command refuses to start until the other schema holds the contract it calls, `admin.authenticate` returning `storage_limit` for the API and `api.used_storage` for the admin process.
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

## Open questions

- Whether withdrawing a service account must void the links it created at once, rather than letting them run until they expire, an hour for an upload and up to a day for a download.
- How a later cycle checks and exports hostile models safely (runner isolation, see [ADR 0003](adr/0003-runner-jobs-volume.md)).
