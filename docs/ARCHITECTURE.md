# Architecture (v1)

This describes the target the [Kourou board](https://github.com/orgs/neblens/projects/2) sets.

Built so far: the API with organisations, service accounts, model version storage, model tags with their storage totals and model deletion (routes in [API.md](API.md)), the job queue with its `purge-files` jobs, and the `migrate` binary.

## Overview

```mermaid
flowchart LR
  operator[Operator, admin CLI] -- HTTPS, admin key --> api[API]
  client[Clients] -- HTTPS, service account key --> api
  device[Devices, site relays] -- HTTPS, signed link --> api
  api --> pg[(Postgres)]
  api --> s3[(S3-compatible storage)]
  api -- webhooks --> client
  worker[Worker] --> pg
  worker --> s3
  worker -- starts, no network --> runner[Runner containers]
```

## Components

### API

- Go, `cmd/api`, stdlib `net/http`, port 3100 in development.
- `api` serves the routes over the domain interfaces, and `main` reads the environment variables, opens the drivers and passes them in.
- Domain packages declare the `Repository` and `Storage` interfaces they need, and the drivers implement them, see [ADR 0001](adr/0001-database-and-storage-drivers.md).
- Authenticates each request by the calling service account's key, which belongs to one organisation and can be withdrawn at any time.
- Answers `401` with no detail to a refused key, so it learns nothing about what exists.
- Scopes every query by the service account's organisation, answering the same `404` for a missing resource and another organisation's.
- Streams every byte between clients and the storage, never loading a whole file in memory.
- Checks only each file's SHA-256 on arrival for now: the structure and architecture checks wait for the first runner.
- Takes each file in byte-range chunks resumed from the last byte received, each file within its organisation's size cap.
- Sweeps unfinished uploads every 10 minutes, cancelling those past their lifetime, until the worker exists, each instance skipping the versions another one is cancelling.
- Queues check and export jobs for the worker, returning the existing build for an export already made.
- Issues signed upload links valid for one file and one hour, and receives the raw file itself, so the storage stays private.
- Issues signed download links valid for one build and a short time, and serves them with HTTP range requests so downloads resume.
- Notifies subscribed service accounts by webhook when an upload completes and when an export completes or fails, retrying for a while before dropping.
- Every notification carries the model's used storage: each version and each build with its size, and the model's total.

### Admin API

- Routes under `/admin/`, served by the same API process.
- Authenticates with the `ADMIN_KEY` setting, compared in constant time, and refuses service account keys, as client routes refuse the admin key.
- Creates and lists organisations.
- Sets an organisation's storage limit in bytes, `-1` meaning unlimited, and returns its used and available storage.
- Registers, lists and withdraws an organisation's service accounts, returning a new service account key once, never again.
- A command-line tool (`cmd/kourou-admin`) calls the admin API for operators, so it holds no logic of its own.

### Worker

- Go, runs apart from the API, so a slow or crashing export never slows uploads and downloads.
- Takes jobs from the job queue, starts one throwaway runner per job through the runner backend, hands it its inputs and collects its outputs.
- The runner backend is a pluggable interface, picked by configuration.
- Stores builds beside their version, and records a failure with its reason.
- Cancels uploads left unfinished past their lifetime and removes files through `purge-files` jobs, taking both over from the API once it exists.

### Job queue

- Jobs live in one Postgres `jobs` table, each with a kind, and a consumer claims only the kinds it handles with `FOR UPDATE SKIP LOCKED`, behind the `job.Queue` interface, see [ADR 0002](adr/0002-job-queue.md).
- The API enqueues check and export jobs for the worker, and `purge-files` jobs of at most 100 files of one organisation when uploads are cancelled or a version or model is deleted, in the same transaction as the change that needs it.
- Removing files from the storage happens only in `purge-files` jobs, while the cancel or deletion clears their rows at once so storage totals drop immediately.
- Delivery is at least once: a claimed job holds a lease, and a consumer that dies lets the lease expire so another one retries the job.
- A failed job is retried after 10 seconds, doubling up to one hour, with no attempt limit, and keeps its last error.
- Every job is idempotent, so a retry never produces a second build or fails on a file already removed.
- The API drains `purge-files` jobs every 5 seconds until the worker exists.
- A job carries its organisation from enqueue to claim, and the worker processes it as that organisation.

### Runner backend

- Starts one runner for a job, behind one `RunnerBackend` interface: image, inputs, CPU, GPU, memory and time limits in, outputs or a failure reason out.
- Every backend guarantees the runner isolation below: no network, no secret, no storage access, gone after the job.
- Cancelling the job context stops the runner.
- First backends: the Docker API under Compose, Kubernetes Jobs under Helm.
- Serverless backends, each built when a customer asks, learn a job's end through a webhook the platform calls on the API.

### Runners

- Python containers holding the ML toolchains, started only by the worker.
- Check uploaded models, convert them per runtime, quantize them and compare a build's answers with the original's.
- Run with no network, no secret and no access to the storage or other models, since opening an uploaded model can run code it carries.

### Postgres

- Holds organisations, service accounts, models, versions, uploads, builds, profiles, sample sets, subscriptions and jobs.
- Root tables (service accounts, models, profiles, subscriptions, jobs) carry an `organisation_id`, and child tables reach it through their parent.
- Reached through pgx (`pgxpool`), only from the `driver/postgres` driver, which holds every SQL query and has no alternative.
- The Go code owns the schema and its migrations, embedded SQL files in `driver/postgres/migrations` applied by `migrate` before the API, which refuses to start while one is pending.
- A migration is a `YYYYMMDDHHMMSS_name.up.sql` and `.down.sql` pair, applied in name order, each in its own transaction.
- Tag storage totals are summed at query time in one query per request, with no stored total and no background check.

### S3-compatible storage

- Holds version files, builds and sample sets.
- Any S3-compatible backend (AWS S3, MinIO, Ceph, SeaweedFS), so customers self-host it.
- Reached through the `model.Storage` interface, implemented by the `driver/s3` driver, the only driver until a customer asks for another, such as Azure Blob.
- Reachable only from the API and the worker, never from outside.
- One bucket for every organisation, each under its own key prefix, derived from the authenticated organisation, never from the request.

## Edition

- One public edition under the Elastic License 2.0, which forbids offering it to third parties as a hosted service.
- An install serves one or many organisations, which the operator creates: the first start creates a default one, so a single company never has to think about organisations.
- A hosted offering is a separate application calling the admin API.

## Configuration

An install needs one Postgres database, one S3 bucket and an admin key, nothing else.

| Variable               | What it sets                                 |
| ---------------------- | -------------------------------------------- |
| `DATABASE_URL`         | The Postgres database                        |
| `S3_ENDPOINT`          | The S3-compatible endpoint, empty for AWS S3 |
| `S3_REGION`            | The bucket region, `us-east-1` by default    |
| `S3_BUCKET`            | The bucket holding every file                |
| `S3_ACCESS_KEY_ID`     | The storage access key                       |
| `S3_SECRET_ACCESS_KEY` | The storage secret key                       |
| `ADMIN_KEY`            | The key the admin API accepts, from which the signed link key is derived, so rotating it voids open links |
| `PORT`                 | The API port, `3100` by default              |
| `MAX_CONFIG_SIZE`      | The default cap in bytes on a config file, `1048576` by default |
| `MAX_WEIGHTS_SIZE`     | The default cap in bytes on a weights file, `2147483648` by default |

## Deployment

- Production: Kubernetes through a Helm chart, and Docker Compose for small installs.
- Only the API is public; Postgres, the storage and the worker stay on a private network.
- Development: the devcontainer runs the Go toolchain, with Postgres and SeaweedFS as extra containers.
- Development: `postgres` hosts `kourou` (`DATABASE_URL`), `postgres-test` hosts `kourou_test` (`TEST_DATABASE_URL`) and `kourou_e2e` (`E2E_DATABASE_URL`).
- Development: SeaweedFS shares the devcontainer network, with S3 on port 3900, never forwarded to the host.

## Open questions

- How runner inputs and outputs move under each backend: a mounted volume under Docker, a shared volume or init container under Kubernetes.
- Which setting picks the runner backend, and each backend's own settings.
- How a serverless runner gets its inputs and returns its outputs with no network and no storage access.
- Fixed limits: download link lifetime, sample set size.

## Settled

- An unfinished upload's lifetime is chosen per upload, 24 hours by default and from 1 hour to 30 days.
- Received parts of unfinished uploads count toward used storage.
- An upload answers at once, and its model check runs later, its state read on the version.
