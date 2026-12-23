# Architecture overview

This page describes Kourou's components, how a request travels through them, and the technical choices behind each one. The database has its own page, [database.md](database.md), and so do the security boundaries, [security.md](security.md), and the Go modules, [codebase.md](../development/codebase.md). For how an operator runs them, see the [operator overview](https://kourou.neblens.com/operate/overview/).

## The big picture

Kourou is three Go processes in front of one Postgres database and its [storage](#storage): one bucket or directory, plus any bucket the operator declares for some organizations.

```mermaid
flowchart LR
  operator[Operator, kouadm] -- mutual TLS, ML-DSA certificate --> admin[Admin process]
  admin --> pg
  admin -- check only --> s3
  client[Clients] -- HTTPS, service account key --> api[API]
  device[Devices, site relays] -- HTTPS, signed link --> devices[Devices API]
  api --> pg[(Postgres)]
  devices --> pg
  api --> s3[(Storage)]
  devices -- read only --> s3
  api -- signed webhooks --> client
  api -- wrap and unwrap data keys --> kms[Key service]
  devices -- unwrap data keys --> kms
  admin -- encrypt location credentials --> kms
```

What each process serves and holds is in the [operator overview](https://kourou.neblens.com/operate/overview/#what-you-deploy), and Postgres also holds the [job queue](#job-queue). The key service is an OpenBao or a Vault Enterprise, and no process starts without its settings, see [encryption at rest](security.md#encryption-at-rest).

Two things are deliberately absent. There is no worker and no runner, because nothing in Kourou opens an uploaded file yet; export and model checks bring them back later, see the [roadmap](../product/overview.md#roadmap). And there is no user interface, since every client is software.

## How a build travels

An upload goes through the API and a download through the devices API.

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
  A-)F: webhook (build.stored)
  F->>A: POST .../links
  A-->>F: signed download link
  F-->>D: hands over the link
  D->>V: GET link, Range
  V->>S: read range
  V-->>D: bytes
```

## Components

### API

The API's `main` only reads the environment, opens the drivers and hands them to the `api` package, which works over the domain interfaces alone, so the same code serves any database or storage implementation, see [ADR 0001](../adr/0001-database-and-storage-drivers.md).

What it does beyond serving routes, and why:

- **Authentication.** It checks each key through a function of the admin schema, see [database.md](database.md#functions-across-the-schemas).
- **Streaming.** It streams every upload to the storage, never holding a whole file in memory, so the storage stays private and a multi-gigabyte build costs no more memory than a small one.
- **Sweeping.** Three loops cancel unfinished uploads past their lifetime, delete the notifications kept for replay once they pass 30 days, and delete the [rate budgets](database.md#rate-budgets) that are full again. Each instance skips the uploads another one is canceling, so several can run side by side.
- **Background jobs.** It drains the job queue, see [Job queue](#job-queue).
- **Rate limits and webhook safety**, see [security.md](security.md#rate-limits).

### Devices API

The devices API serves a download link and nothing else, so the process facing the most numerous and least trusted callers holds the least, see [process separation](https://kourou.neblens.com/operate/security/process-separation/). It is kept small on purpose:

- **Streaming.** It streams the file by byte range, never holding it in memory, so a device resumes without rereading the file, and it cuts a transfer that stops moving, so a vanished device frees its storage reader.
- **Download usage.** It counts the bytes it serves for the organization and for each tag the model carried when the download started, and flushes them to the database every few seconds and at shutdown.
- **Download limits.** At the first byte it reads the limits and saved usage of the organization and of those tags in one round trip, adds the bytes it has not flushed yet, and refuses the download when one is at or over its limit.

### Admin process

The admin process serves the admin API and terminates strict post-quantum mutual TLS itself, see [security.md](security.md#the-admin-api). It manages organizations, limits, service accounts and [storage locations](../product/concepts.md#storage-locations), and what it holds is in [process separation](https://kourou.neblens.com/operate/security/process-separation/).

- **Diagnostic.** It reaches the storage only to check it for the install diagnostic, and never writes to it. The [diagnostic reference](https://kourou.neblens.com/operate/reference/client/install/write-a-diagnostic/) lists what is reported.
- **Instances.** Every instance of the three processes records itself in the `admin` schema at startup and every `job.SweepInterval`, and forgets itself on a clean stop. Its secrets are masked in the process before the write, so none reaches the database.
- **Migrations.** Its binary also carries `admin migrate`, which applies every migration of both schemas as the database owner, never as the admin process's own login.

### Clients

The repository ships the clients too: Go, Node and browser SDKs and the `kourou` CLI for the API, and a Go admin library and the `kouadm` CLI for the admin API, see [codebase.md](../development/codebase.md#modules).

### Storage

There are two drivers. The S3 driver works with any S3-compatible backend, so customers self-host it on whatever they already run. The filesystem driver suits small single-host installs; it confines every key to its directory and writes each file atomically. Another driver, such as Azure Blob, is built only when a customer asks for it.

A new build goes to the [storage location](../product/concepts.md#storage-locations) its organization is attached to, and records it. Nothing falls back to the default storage: a client's files must not land outside the bucket chosen for them. A named location that fails therefore answers 503 to uploads and downloads of its own organizations only, see [what that answer says](security.md#storage-location-checks).

A bucket that stops answering must not hold requests and job loops forever, so the S3 driver limits its calls on files and buckets, on the default storage too:

| Call                                   | Limit                                                |
| -------------------------------------- | ---------------------------------------------------- |
| Connecting, then the TLS handshake     | 5 s each                                             |
| Starting, aborting, deleting, checking | 20 s                                                 |
| A download's first response            | 10 s per try                                         |
| A chunk                                | 60 s without the bucket reading or answering         |
| Assembling a file                      | The time the last chunk holds its claim on the build |

A chunk's limit never runs while Kourou waits for the client's bytes, which have their [own rule](security.md#chunks). Assembly takes longer the larger the file, so the short limits would cut large builds: it is bounded by the claim, which grows with the size.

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

- **At least once.** A claimed job holds a lease, which its consumer renews every third of the way through while the handler runs, so a slow job is not claimed twice. If the consumer dies, the lease expires and another consumer retries the job. If a renewal fails or finds the claim lost, the consumer cancels the handler and records no outcome, so the job returns when its lease expires. Every job must therefore be idempotent, so a retry never fails on a file already removed.
- **Fair between organizations.** A job carries its organization from enqueue to claim, and only a few jobs of one kind and organization run at once, so one organization's backlog never starves the others.
- **Isolated loops.** Each kind runs in its own 8 loops, so a dead subscriber never delays purges. Several loops and a cap of 2 running jobs per kind and organization keep one organization's dead subscriber or slow bucket from holding every loop. Four organizations on slow or silent buckets can still hold all 8 purge loops: on silent ones until their retries space out, on slow ones for as long as their jobs run, up to about 67 minutes each.
- **Retries without a cap.** A failed job backs off exponentially and keeps its last error, unless its handler names its own delay or gives up.

The two kinds today:

- **`purge-files`** removes the files of canceled uploads and of deleted builds, versions and models. The cancel or delete clears the database rows at once, so storage totals drop immediately, and only the job touches the storage.
  - Each job holds files of one storage location, so files left in one never keep another in use.
  - It gives up when the bucket no longer exists, since no retry could remove the files, and retries every other failure.
  - When the storage does not answer at all, it stops at the first unanswered call instead of waiting out each file.
- **`notify-upload`** is one delivery of one event to one subscription, on the schedule of [the events reference](https://kourou.neblens.com/use/reference/api/subscriptions/events/). It keeps its name from when it only announced stored builds, so jobs queued before an upgrade still run.
  - It is enqueued in a savepoint of the change, so a failure to enqueue is logged and never fails the change.
  - It carries the retry count its organization had when the event was created, so changing the setting never affects a queued notification. A job without one keeps 14.
  - It reads the model's storage at each attempt and never holds it, so a retry never posts stale figures. Only `model.deleted` keeps data in the job, the deleted tags, since the model is gone by delivery time.
  - Each subscription keeps a `pending` counter that a trigger on `api.jobs` raises on every insert and lowers on every delete, cascades included, so no path through the queue can leave it wrong. The cap compares that counter rather than counting jobs.
  - A subscription delete cascades to its queued jobs, and a worker finishing a dropped job succeeds. The delete takes the organization's subscriptions lock, like create and notify, so it never races the cap check. It locks the jobs before the subscription, the order a finishing worker takes them in, so the two never deadlock.
  - A replay enqueues this same job for a kept notification, so the cap, the retries and the signing are those of a first delivery.

The expiry sweep runs one transaction per organization, so one organization's failure leaves the others' cancels and events intact.

### Observability

Every process (`kourou-api`, `kourou-devices`, `kourou-admin`) logs and traces through OpenTelemetry, with providers injected rather than read from globals, so big accounts can point their own collector at Kourou while an install still needs no collector, see [ADR 0005](../adr/0005-telemetry-opentelemetry.md).

What a contributor must keep true:

- Nothing that could leak a credential is ever exported: no query string (it can carry a signed link), no `Authorization` header, no body, no configuration, and no subscription URL or secret.
- The API and the devices API never adopt a client's `traceparent` as the trace's parent, only link it, while the admin process does adopt it.
- A dropped notification is logged with enough to find it: its organization, subscription and event.

## Decision records

The choices that shape the whole system, and the alternatives they rejected, are recorded one per file in [contributing/adr](../adr/).
