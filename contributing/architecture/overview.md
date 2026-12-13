# Architecture overview

This page describes Kourou's components, how a request travels through them, and the technical choices behind each one. The database has its own page, [database.md](database.md), and so do the security boundaries, [security.md](security.md), and the Go modules, [codebase.md](../development/codebase.md). For how to run the components, see [deployment.md](../operations/deployment.md).

## The big picture

Kourou is three Go processes in front of one Postgres database and one storage bucket or directory.

```mermaid
flowchart LR
  operator[Operator, kouadm] -- mutual TLS, ML-DSA certificate --> admin[Admin process]
  admin --> pg
  client[Clients] -- HTTPS, service account key --> api[API]
  device[Devices, site relays] -- HTTPS, signed link --> devices[Devices API]
  api --> pg[(Postgres)]
  devices --> pg
  api --> s3[(Storage)]
  devices -- read only --> s3
  api -- signed webhooks --> client
```

- The **API**, also called the services API, serves every client request and mints the signed links. It is the only process that writes to the storage.
- The **devices API** serves the downloads that signed links open, and nothing else. It reads the storage and verifies links, but cannot mint one, see [ADR 0006](../adr/0006-device-api-and-asymmetric-links.md).
- The **admin process** serves operators: organizations, limits and service accounts. It never sees a model or a file.
- **Postgres** holds all metadata and the job queue. It is the only database Kourou supports.
- The **storage** holds build files. It is never reachable from outside: every byte passes through the API or the devices API.

Each surface lives under `/v1` on its own port: the services API on 3100 and the devices API on 3101 in development, with the admin process on 3102. In production only the devices port needs to face devices, see [requirements](https://kourou.neblens.com/operate/guides/custom-deployment/requirements/#network).

Two things are deliberately absent. There is no worker and no runner, because nothing in Kourou opens an uploaded file yet; export and model checks bring them back later, see the [roadmap](../product/overview.md#roadmap). And there is no user interface, since every client is software.

## How a build travels

An upload and a download both go through the API, which streams the bytes and never holds a whole file in memory.

```mermaid
sequenceDiagram
  participant P as Pipeline (key)
  participant A as API
  participant V as Devices API
  participant S as Storage
  participant F as Fleet platform
  participant D as Device
  P->>A: POST .../builds (size, sha256)
  A-->>P: signed upload link
  loop each chunk
    P->>A: PUT link, Content-Range
    A->>S: write part
  end
  A->>A: check SHA-256, store build
  A-)F: webhook build.stored
  F->>A: POST .../links
  A-->>F: signed download link
  F-->>D: hands over the link
  D->>V: GET link, Range
  V->>S: read range
  V-->>D: bytes
```

The client declares size and checksum up front, so limits are checked before any byte is sent. The device never holds a key, only a link that opens one file for a short time. A service account downloads the same way, by minting a link first.

## Components

### API

The API's `main` only reads the environment, opens the drivers and hands them to the `api` package, which works over the domain interfaces alone, so the same code serves any database or storage implementation, see [ADR 0001](../adr/0001-database-and-storage-drivers.md).

What it does beyond serving routes, and why:

- **Authentication.** It checks each key through one database function owned by the admin schema, and holds no other privilege on admin data, see [database.md](database.md#functions-across-the-schemas).
- **Migrations.** It has no `migrate` command and refuses to start until the migration history is applied, see [database.md](database.md#migrations).
- **Streaming.** It streams every upload to the storage, never holding a whole file in memory, so the storage stays private and a multi-gigabyte build costs no more memory than a small one.
- **Slow clients.** It cuts an upload that stops moving, so a vanished client frees its connection.
- **Signed links.** It signs upload and download links with its private key, see [security.md](security.md#signed-links).
- **Sweeping.** It periodically cancels unfinished uploads past their lifetime, each instance skipping the uploads another one is canceling, so several instances can run side by side.
- **Background jobs.** It drains the job queue, see [Job queue](#job-queue).
- **Rate limits and webhook safety**, see [security.md](security.md#rate-limits).

### Devices API

The devices API serves a download link and nothing else, so the process facing the most numerous and least trusted callers holds the least. It is kept small on purpose:

- **Streaming.** It streams the file by byte range, never holding it in memory, so a device resumes without rereading the file, and it cuts a transfer that stops moving, so a vanished device frees its storage reader.
- **Verify only.** It holds the link public key, so it can check a link and never mint one.
- **Least data.** It holds read-only storage credentials and reaches the database only through a few functions, see [database.md](database.md#functions-across-the-schemas).
- **Download usage.** It counts the bytes it serves and flushes them to the database every few seconds and at shutdown, and it checks the monthly limit on each request, adding the bytes it has not yet flushed.
- **No migrations.** It owns no schema, so it has no `migrate` command and refuses to start until the migration history is applied.
- **Rate limit.** It limits per client IP only, since a link carries no key, see [configuration reference](https://kourou.neblens.com/operate/guides/custom-deployment/configuration/#rate-limits).

### Admin process

The admin process serves the admin API and terminates strict post-quantum mutual TLS itself, see [security.md](security.md#the-admin-api). It is kept small on purpose, so that compromising it gives as little as possible: it holds no storage credentials and no link key, and reaches only the `admin` schema, plus each organization's used storage and downloaded bytes through two functions, see [database.md](database.md). Its binary also carries `admin migrate`, which applies every migration of both schemas as the database owner, never as the admin process's own login. Running it is covered in [deployment.md](../operations/deployment.md#keys-and-certificates).

### Clients

The repository ships the clients too: a Go SDK and the `kourou` CLI for the API, and a Go admin library and the `kouadm` CLI for the admin API, see [clients.md](../reference/clients.md).

### Storage

Build files live in one bucket or one directory for every organization, each organization under its own key prefix. The prefix comes from the authenticated organization, never from the request, so a client cannot address another organization's files.

There are two drivers. The S3 driver works with any S3-compatible backend, so customers self-host it on whatever they already run. The filesystem driver suits small single-host installs; it confines every key to its directory and writes each file atomically. Another driver, such as Azure Blob, is built only when a customer asks for it.

The operator creates the bucket or the directory, never Kourou. The services API checks at startup that it exists and is usable, and stops otherwise, see [deployment.md](../operations/deployment.md#storage).

### Job queue

Some work must happen after a request returns: removing files from the storage, and delivering webhooks. Rather than add a message broker, Kourou keeps jobs in a Postgres table, see [ADR 0002](../adr/0002-job-queue.md). A job is enqueued in the same transaction as the change that needs it, so it is never lost or orphaned.

```mermaid
flowchart LR
  req[Request: delete, cancel, store] -- same transaction --> jobs[(jobs table)]
  jobs -- purge loop --> purge[purge-files]
  jobs -- notify loops --> notify[notify-upload]
  purge --> s3[(Storage)]
  notify --> hook[Subscriber webhook]
```

The design choices that matter when you add a job kind:

- **At least once.** A claimed job holds a lease; if its consumer dies, the lease expires and another consumer retries it. Every job must therefore be idempotent, so a retry never fails on a file already removed.
- **Fair between organizations.** A job carries its organization from enqueue to claim, and only a few jobs of one kind and organization run at once, so one organization's backlog never starves the others.
- **Isolated loops.** Notifications run in their own loops, apart from purges, so a dead subscriber delays neither purges nor other organizations.
- **Retries without a cap.** A failed job backs off exponentially and keeps its last error, unless its handler names its own delay or gives up.

The two kinds today:

- **`purge-files`** removes the files of canceled uploads and deleted versions or models. The cancel or delete clears the database rows at once, so storage totals drop immediately, and only the job touches the storage.
- **`notify-upload`** is one delivery of one event to one subscription. It is enqueued with the build's store, but in a savepoint, so a failure to enqueue is logged and never fails the store. It follows the delivery schedule in [the HTTP API reference](https://kourou.neblens.com/use/reference/api/subscriptions/build-stored-event/).

### Observability

Every process (`kourou-api`, `kourou-devices`, `kourou-admin`) logs and traces through OpenTelemetry, with providers injected rather than read from globals, so big accounts can point their own collector at Kourou while an install still needs no collector, see [ADR 0005](../adr/0005-telemetry-opentelemetry.md).

What a contributor must keep true:

- Every request is logged as one `request` record and traced, with the caller's identity when known, and every response but the health check's carries a `traceresponse` header whose trace ID a client quotes as its request ID.
- Nothing that could leak a credential is ever exported: no query string (it can carry a signed link), no `Authorization` header, no body, no configuration, and no subscription URL or secret.
- The API and the devices API never adopt a client's `traceparent` as the trace's parent, only link it, while the admin process does adopt it.
- A dropped notification is logged with enough to find it: its organization, subscription and event.

## Decision records

The choices that shape the whole system, and the alternatives they rejected, are recorded one per file in [contributing/adr](../adr/).
