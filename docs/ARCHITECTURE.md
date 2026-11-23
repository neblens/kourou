# Architecture (v1)

Only the API skeleton exists: this describes the target the [Kourou board](https://github.com/orgs/neblens/projects/2) sets.

## Overview

```mermaid
flowchart LR
  operator[Operator, admin CLI] -- HTTPS, admin key --> api[API]
  client[Client systems] -- HTTPS, system key --> api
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

- Go, `ce/cmd/api`, stdlib `net/http`, port 3100 in development.
- Authenticates each request by the calling system's key, which belongs to one organisation and can be withdrawn at any time.
- Answers `401` with no detail to a refused key, so it learns nothing about what exists.
- Scopes every query by the system's organisation, answering the same `404` for a missing resource and another organisation's.
- Streams every byte between clients and the storage, never loading a whole file in memory.
- Takes uploads in parts, verifies each file's checksum on arrival, and resumes an interrupted upload from the last part received.
- Queues check and export jobs for the worker, returning the existing build for an export already made.
- Issues signed download links valid for one build and a short time, and serves them with HTTP range requests so downloads resume.
- Notifies subscribed systems by webhook when an upload completes and when an export completes or fails, retrying for a while before dropping.
- Every notification carries the model's used storage: each version and each build with its size, and the model's total.

### Admin API

- Routes under `/admin/`, served by the same API process.
- Authenticates with the `ADMIN_KEY` setting, compared in constant time, and refuses system keys, as system routes refuse the admin key.
- Creates and lists organisations.
- Sets an organisation's storage limit in bytes, `-1` meaning unlimited, and returns its used and available storage.
- Registers, lists and withdraws an organisation's systems, returning a new system key once, never again.
- A command-line tool (`ce/cmd/kourou-admin`) calls the admin API for operators, so it holds no logic of its own.

### Worker

- Go, runs apart from the API, so a slow or crashing export never slows uploads and downloads.
- Takes jobs from the job queue, starts one throwaway runner per job through the runner backend, hands it its inputs and collects its outputs.
- The job queue and the runner backend are both pluggable interfaces, picked by configuration.
- Stores builds beside their version, and records a failure with its reason.
- Cleans up uploads left unfinished past the fixed limit.

### Job queue

- The API enqueues check and export jobs, and the worker claims them, both through one `Queue` interface.
- Delivery is at least once: a claimed job holds a lease, and a worker that dies lets the lease expire so another worker retries the job.
- Every job is idempotent, so a retry never produces a second build.
- A job carries its organisation from enqueue to claim, and the worker processes it as that organisation.
- Default: a Postgres table claimed with `FOR UPDATE SKIP LOCKED`, so an install still needs only Postgres and one bucket.

### Runner backend

- Starts one runner for a job, behind one `RunnerBackend` interface: image, inputs, CPU, GPU, memory and time limits in, outputs or a failure reason out.
- Every backend guarantees the runner isolation below: no network, no secret, no storage access, gone after the job.
- Cancelling the job context stops the runner.
- Defaults: the Docker API under Compose, Kubernetes Jobs under Helm.

### Runners

- Python containers holding the ML toolchains, started only by the worker.
- Check uploaded models, convert them per runtime, quantize them and compare a build's answers with the original's.
- Run with no network, no secret and no access to the storage or other models, since opening an uploaded model can run code it carries.

### Postgres

- Holds organisations, systems, models, versions, uploads, builds, profiles, sample sets, subscriptions and jobs.
- Root tables (systems, models, profiles, subscriptions, jobs) carry an `organisation_id`, and child tables reach it through their parent.
- Reached through pgx (`pgxpool`).
- The Go code owns the schema and its migrations, applied when the API starts.

### S3-compatible storage

- Holds version files, builds and sample sets.
- Any S3-compatible backend (AWS S3, MinIO, Ceph, SeaweedFS), so customers self-host it.
- Reachable only from the API and the worker, never from outside.
- One bucket for every organisation, each under its own key prefix, derived from the authenticated organisation, never from the request.

## Edition

- One edition in `ce/`, under the Elastic License 2.0, which forbids offering it to third parties as a hosted service.
- An install serves one or many organisations, which the operator creates: the first start creates a default one, so a single company never has to think about organisations.

## Configuration

An install needs one Postgres database, one S3 bucket and an admin key, nothing else.

| Variable               | What it sets                        |
| ---------------------- | ----------------------------------- |
| `DATABASE_URL`         | The Postgres database               |
| `S3_ENDPOINT`          | The S3-compatible endpoint          |
| `S3_BUCKET`            | The bucket holding every file       |
| `S3_ACCESS_KEY_ID`     | The storage access key              |
| `S3_SECRET_ACCESS_KEY` | The storage secret key              |
| `ADMIN_KEY`            | The key the admin API accepts       |
| `PORT`                 | The API port, `3100` by default     |

## Deployment

- Production: Kubernetes through a Helm chart, and Docker Compose for small installs.
- Only the API is public; Postgres, the storage and the worker stay on a private network.
- Development: the devcontainer runs the Go toolchain, with Postgres and SeaweedFS as extra containers.
- Development: `postgres` hosts `kourou` (`DATABASE_URL`), `postgres-test` hosts `kourou_test` (`TEST_DATABASE_URL`) and `kourou_e2e` (`E2E_DATABASE_URL`).
- Development: SeaweedFS shares the devcontainer network, with S3 on port 3900, never forwarded to the host.

## Open questions

- How runner inputs and outputs move under each backend: a mounted volume under Docker, a shared volume or init container under Kubernetes.
- Which setting picks the queue and the runner backend, and each backend's own settings.
- Whether an upload's model check answers synchronously or through a notification, since it needs a runner.
- Whether parts of unfinished uploads count toward an organisation's storage limit.
- Migration tool, a new dependency to approve.
- Where the download link signing key comes from without adding a setting, such as generated once and kept in Postgres.
- Fixed limits: unfinished upload lifetime, download link lifetime, sample set size.
