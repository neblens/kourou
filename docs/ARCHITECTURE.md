# Architecture (v1)

This describes the target the Notion [Product backlog](https://app.notion.com/p/42be2309ac1c81bcb647e8f7e8593532) sets.

Built so far: the API and the admin process with its `kouadm` CLI and its Rust admin client, with organisations, service accounts, model version storage, model tags with their storage totals, model deletion, and model export profiles with the builds they queue (routes in [API.md](API.md)), the job queue with its `purge-files`, `check-model` and `export-model` jobs, the worker with the check runner (`runners/check`), the ONNX Runtime export runner (`runners/export`) and the Docker and local runner backends, the S3 and filesystem storage drivers, and the sqlx migrations the admin binary applies.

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
  worker[Worker] --> pg
  worker --> s3
  worker -- starts, no network --> runner[Runner containers]
```

## Components

### API

- Go, `server/api/cmd/api`, stdlib `net/http`, port 3100 in development.
- The repository is a Go workspace (`go.work`): the `core/` module holds `domain/` (stdlib only), and `server/` holds every Go server module: `api/` and `worker/`, one per service, and `common/` with `driver/` and `web/` (shared HTTP helpers and the error-to-status table).
- A Cargo workspace at the root holds `client/admin` (the `kourou-admin` library), `client/kouadm` (the `kouadm` CLI), `server/admin` (the admin process) and `core/pqtls` (the `kourou-pqtls` TLS policy crate).
- The client crates import no server code, except that `kouadm`'s tests start the admin process in-process as a dev-dependency.
- No service module imports another.
- `api` serves the client routes over the domain interfaces, and `main` reads the environment variables, opens the drivers and passes them in.
- Answers `404` on `/admin/`, which only the admin process serves.
- Domain packages declare the `Repository` and `Storage` interfaces they need, and the drivers implement them, see [ADR 0001](adr/0001-database-and-storage-drivers.md).
- Authenticates each request by the calling service account's key, which belongs to one organisation and can be withdrawn at any time.
- Answers `401` with no detail to a refused key, so it learns nothing about what exists.
- Scopes every query by the service account's organisation, answering the same `404` for a missing resource and another organisation's.
- Streams every byte between clients and the storage, never loading a whole file in memory.
- Takes each version as one archive in byte-range chunks resumed from the last byte received, within its organisation's size cap.
- Checks the archive's SHA-256 on arrival and queues a `check-model` job in the same transaction that stores it, the runner doing the rest of the check.
- Sweeps unfinished uploads every 10 minutes, cancelling those past their lifetime, each instance skipping the versions another one is cancelling.
- Queues export jobs for the worker, returning the existing build for an export already made.
- Signs links with `LINK_KEY`, derived into the signing key, so rotating it voids open links.
- Issues signed upload links valid for one archive and one hour, and receives the raw archive itself, so the storage stays private.
- Issues signed download links valid for one build and a short time, and serves them with HTTP range requests so downloads resume.
- Notifies subscribed service accounts by webhook when an upload completes and when an export completes or fails, retrying for a while before dropping.
- Every notification carries the model's used storage: each version and each build with its size, and the model's total.

### Admin process

- Rust, crate `kourou-admin-server` at `server/admin`, binary `admin`, on axum and sqlx, serves the admin API under `/admin/` on `ADMIN_PORT`, `3101` by default, on IPv4 and IPv6, see [ADR 0004](adr/0004-admin-process-post-quantum-mtls.md).
- Reads only the database, archive cap and TLS settings, so it holds no storage credentials and no link key.
- Terminates TLS itself: TLS 1.3 only, key exchange limited to X25519MLKEM768, SECP256R1MLKEM768 and MLKEM1024, since the rustls aws-lc-rs provider lacks SecP384r1MLKEM1024.
- The TLS policy lives in the `kourou-pqtls` crate (`core/pqtls`), shared with the admin client.
- Serves HTTP/1.1 and HTTP/2, picked by ALPN.
- Requires a client certificate verified against `ADMIN_CLIENT_CA`, a PEM bundle of a CA or of the operators' self-signed client certificates.
- Every certificate of the client's chain, and the server's, must carry an ML-DSA key, and it refuses to start otherwise, or with an empty bundle, a missing file, a pending migration or an applied migration it does not know.
- The startup error names a bad certificate by position, such as "ADMIN_TLS_CERT holds certificate 2, which carries no ML-DSA key".
- A refused certificate, key exchange or version, or a connection with no client certificate, fails the handshake with no HTTP status.
- It reaches Postgres over TLS as the `sslmode` of `DATABASE_URL` asks, trusting the Mozilla roots or the CA file in `sslrootcert`.
- It fails to start within 5 seconds when Postgres is unreachable.
- Has no `/healthz`, so probes use TCP.
- Has no CRL: revoke a certificate by removing it from the bundle, or rotating the CA, and restarting, since certificates are read at startup only.
- Its server key is a PKCS#8 ML-DSA key, in OpenSSL's default format or seed-only.
- Rustls-based clients are proven against it.
- Creates and lists organisations.
- Sets an organisation's storage limit in bytes, `-1` meaning unlimited, and returns its used and available storage.
- Registers, lists and withdraws an organisation's service accounts, returning a new service account key once, never again.
- The `kouadm` CLI (`client/kouadm`, Rust) calls the admin API for operators through the `kourou-admin` library (`client/admin`), so it holds no logic of its own.
- The library enforces the TLS policy itself: TLS 1.3, an ML-KEM key exchange and ML-DSA keys across the whole chain, with an ML-DSA client certificate.
- It verifies the server against the profile's CA file and refuses a server chain holding a non ML-DSA key.
- The library refuses a URL that is not `https` or carries credentials, a query or a fragment, never follows a redirect and never retries.
- Each profile is a folder holding `url`, `client.pem`, `client.key` and `ca.pem`, and `--profile` picks one, else the profile named in the `_default` file.
- `profiles use <name>` writes that name to `_default`, so `_default` is never a profile name.
- The profile folders live in `KOUADM_HOME`, else `kouadm` in the user config directory, and the CLI alone reads them, on the operator's machine.
- It lists and creates organisations, sets an organisation's archive cap, and lists, creates and withdraws service accounts, printing tables or, with `--json`, the same fields as JSON.
- A withdrawn service account stays listed with its withdrawal date.
- `kouadm certs ca <dir>` issues the CA, `certs server <dir> <dns_name>...` the admin server certificate, and `certs profile <dir> <name> <url>` a profile with its client certificate, each valid 3650 days.
- Every key is a seed-only ML-DSA-65 key in a file of mode 0600, and `certs` never overwrites an existing file or profile.
- The CA key must sit on the machine issuing profiles, and certificate renewal and revocation are not built yet.
- Storage limit commands are not built yet.

### Worker

- Go, `server/worker/cmd/worker`, runs apart from the API, so a slow or crashing check or export never slows uploads and downloads.
- Takes jobs from the job queue, starts one throwaway runner per job through the runner backend, hands it its inputs and collects its outputs.
- The runner backend is a pluggable interface, picked by `RUNNER_BACKEND`.
- Claims `check-model` and `export-model` jobs, each kind in its own loop polling every 5 seconds.
- A `check-model` job downloads the version's archive from the storage, hands it to the check runner and records the verdict on the version: `pending`, then `accepted` or `refused` with a reason, final once set.
- The 10 minute limit covers only the runner, and a storage failure retries the job.
- A check past 10 minutes, out of memory or crashed is refused, and an infrastructure failure is retried with the version still `pending`.
- An archive download past 30 minutes is retried, and the job's lease covers that download, the check and a margin, so no second worker claims a running check.
- Treats the runner's output as hostile: an invalid verdict is refused, and the reason is capped at 512 characters.
- Holds no link key or admin certificate, only the database and storage settings and its runner backend's.
- An `export-model` job exports an accepted version's pending build with the export runner, stores the build beside its version and records it `ready` with its size and SHA-256, or `failed` with a reason, final once set.
- A `model.onnx` over 2 GiB is refused as an invalid result, like any other invalid runner output.
- The export runner has 30 minutes and storing its build 30 more, and the job's lease covers the archive download, the export, that upload and a margin.
- A build stored but not recorded, its build deleted meanwhile or the database failing, is deleted from the storage.
- The API still cancels expired uploads and drains `purge-files` jobs, which move to the worker later.

### Job queue

- Jobs live in one Postgres `jobs` table, each with a kind, and a consumer claims only the kinds it handles with `FOR UPDATE SKIP LOCKED`, behind the `job.Queue` interface, see [ADR 0002](adr/0002-job-queue.md).
- The API enqueues check and export jobs for the worker, and `purge-files` jobs of at most 100 files of one organisation when uploads are cancelled or a version or model is deleted, in the same transaction as the change that needs it.
- Removing files from the storage happens only in `purge-files` jobs, while the cancel or deletion clears their rows at once so storage totals drop immediately.
- Delivery is at least once: a claimed job holds a lease, and a consumer that dies lets the lease expire so another one retries the job.
- A failed job is retried after 10 seconds, doubling up to one hour, with no attempt limit, and keeps its last error.
- A job stopped by its consumer shutting down is released at once, without counting the attempt.
- Every job is idempotent, so a retry never produces a second build or fails on a file already removed.
- The API drains `purge-files` jobs every 5 seconds, and the worker claims `check-model` and `export-model` jobs.
- Accepting a version queues one `export-model` job per profile's pending build, in the same transaction, and the worker consumes it.
- A job carries its organisation from enqueue to claim, and the worker processes it as that organisation.

### Runner backend

- Starts one runner for a job, behind one `RunnerBackend` interface: image, inputs, CPU, GPU, memory and time limits in, outputs or a failure reason out.
- Every production backend guarantees the runner isolation below: no network, no secret, no storage access, gone after the job.
- The worker creates `<JOBS_DIR>/<job-id>/in` (holding `archive`) and `out` on one shared jobs volume, see [ADR 0003](adr/0003-runner-jobs-volume.md).
- A runner sees `in` read-only as `/in` and `out` read-write as `/out`, and the check runner writes `/out/verdict.json`.
- The export job's `in` holds the model file and `build.json`, with the build's `build_id`, `version_id` and `version_sha256`, and the export runner writes `/out/model.onnx` and `/out/result.json`.
- The worker reads the verdict or result back as a regular file of at most 1 MiB, then removes `<job-id>`.
- Cancelling the job context stops the runner, and the time limit travels in that context.
- `RUNNER_BACKEND` picks the backend: `docker` (default) or `local`.
- `docker` talks to the Docker Engine API over the unix socket `DOCKER_SOCKET`, with the image `CHECK_IMAGE` or `EXPORT_IMAGE`.
- The `docker` container runs as the worker's user, or 65534 when the worker is root so a runner is never root, with no network, a read-only root, every capability dropped, `no-new-privileges`, no environment and only its two job subdirectories of `JOBS_VOLUME` mounted (needs Docker Engine 26 or later), limited to 512 MiB, 1 CPU and 32 processes for a check and to 4 GiB, 2 CPUs, 256 processes and 30 minutes for an export, and is removed afterwards.
- The export runner caps its OpenMP, MKL and Rayon thread pools at its cgroup CPU quota, since they size themselves from the host's cores.
- The Docker socket is root-equivalent on the host, so the socket is never given to anything else.
- `local` is for development only: it runs `python3 -I` on `CHECK_SCRIPT` or `EXPORT_SCRIPT` with the in and out directories as its two arguments, an empty environment and no isolation, and logs a warning.
- `local` is the one exception to the isolation guarantee, and an install never uses it, since an uploaded model is hostile.
- The devcontainer has no Docker, so it sets `RUNNER_BACKEND=local`, and CI tests both backends.
- Next backend: Kubernetes Jobs under Helm, not built yet.
- Under Kubernetes the same contract uses `subPath` mounts, one `readOnly`, on a ReadWriteMany volume shared by the worker and runner pods.
- That volume is an extra requirement for Kubernetes installs.
- An install puts the jobs volume on its own size-capped filesystem (a sized PVC under Kubernetes), so a runner filling it fails jobs, never the host: the Deployment card ships it.
- Model bytes sit on the jobs volume during the job.
- A worker runs one check and one export at once, so its jobs volume holds at least four times the largest archive cap: the check's archive, and the export's archive, extracted weights and ONNX file.
- A runner that fills the jobs volume fails its job for good, like any runner failure.
- The worker makes every directory of a job writable before removing it, so nothing a runner leaves survives, the runner sharing the worker's user.
- Not built yet: a tmpfs `/tmp` scratch for runners and a startup sweep of leftover job directories.
- Serverless backends, each built when a customer asks, learn a job's end through a webhook the platform calls on the API.

### Runners

- Python containers holding the ML toolchains, started only by the worker.
- Check uploaded models, convert them per runtime, quantize them and compare a build's answers with the original's.
- The check runner: `runners/check`, Python stdlib only, reads `/in/archive` and writes one JSON verdict to `/out/verdict.json`.
- It has no architecture allow-list and does not read inputs and outputs yet, see [DOMAIN.md](DOMAIN.md) for its rules.
- `runners/export` holds the ONNX Runtime export, one module and one image per runtime, which reads `/in/build.json` and writes `/out/model.onnx` and `/out/result.json`, and the worker starts it.
- The export runner stamps `kourou.build_id`, `kourou.version_id` and `kourou.version_sha256` into the ONNX file's metadata.
- Run with no network, no secret and no access to the storage or other models, since opening an uploaded model can run code it carries.

### Postgres

- Holds organisations, service accounts, models, versions, uploads, builds, profiles, sample sets, subscriptions and jobs.
- Root tables (service accounts, models, subscriptions, jobs) carry an `organisation_id`, and child tables reach it through their parent.
- Reached by the Go services through pgx (`pgxpool`), only from the `driver/postgres` driver, which holds their SQL queries and has no alternative, and by the admin process through sqlx.
- The admin process owns the schema and its migrations, SQL files in `server/common/driver/postgres/migrations` embedded with `sqlx::migrate!` and applied by `admin migrate up|down|reset --yes`, recorded in `_sqlx_migrations`.
- The API, the worker and the admin serve command refuse to start while a migration is pending or one is unknown, the Go services checking it read-only.
- A migration is a `YYYYMMDDHHMMSS_name.up.sql` and `.down.sql` pair, applied in name order, each in its own transaction under sqlx's lock.
- The `init` migration also seeds the `default` organisation with `uuidv7()`.
- Tag storage totals are summed at query time in one query per request, with no stored total and no background check.

### Storage

- Holds version files, builds and sample sets.
- Either an S3-compatible backend (AWS S3, MinIO, Ceph, SeaweedFS), so customers self-host it, or a filesystem directory.
- `STORAGE_DRIVER` picks `s3` (default) or `fs`, through `storage.Open`.
- Reached through the `model.Storage` interface, implemented by the `driver/storage/s3` and `driver/storage/fs` drivers, another driver such as Azure Blob being built only when a customer asks.
- The `fs` driver suits small single-host installs: the API and the worker must share the `STORAGE_DIR` directory and run as the same user, since its files are readable by their owner only.
- The `fs` driver confines every key to the directory, writes each file to a temporary file then renames it, and leaves empty parent directories behind after a delete.
- The API and the worker both create the S3 bucket at startup if it is missing, and accept one the other just created.
- Reachable only from the API and the worker, never from outside.
- One bucket or directory for every organisation, each under its own key prefix, derived from the authenticated organisation, never from the request.

## Edition

- One public edition under the Elastic License 2.0, which forbids offering it to third parties as a hosted service.
- An install serves one or many organisations, which the operator creates: the first start creates a default one, so a single company never has to think about organisations.
- A hosted offering is a separate application calling the admin API.

## Configuration

An install needs one Postgres database (version 18 or later, for `uuidv7()`), one S3 bucket or one directory the API and worker share, a link key, the admin TLS certificates and a size-capped jobs volume, nothing else.

| Variable               | What it sets                                 |
| ---------------------- | -------------------------------------------- |
| `DATABASE_URL`         | The Postgres database, read by every process |
| `STORAGE_DRIVER`       | The storage driver, `s3` by default or `fs`  |
| `STORAGE_DIR`          | The directory holding every file, required with `fs`, shared by the API and the worker |
| `S3_ENDPOINT`          | The S3-compatible endpoint, empty for AWS S3, only with `s3` |
| `S3_REGION`            | The bucket region, `us-east-1` by default, only with `s3` |
| `S3_BUCKET`            | The bucket holding every file, only with `s3` |
| `S3_ACCESS_KEY_ID`     | The storage access key, only with `s3`       |
| `S3_SECRET_ACCESS_KEY` | The storage secret key, only with `s3`       |
| `LINK_KEY`             | The API's key for signing links, at least 32 characters, so rotating it voids open links |
| `PORT`                 | The API port, `3100` by default              |
| `MAX_ARCHIVE_SIZE`     | The default cap in bytes on a version's archive, `2147483648` by default, read by the API only |
| `ADMIN_PORT`           | The admin process's port, `3101` by default  |
| `ADMIN_TLS_CERT`       | The admin process's server certificate, with an ML-DSA key |
| `ADMIN_TLS_KEY`        | The admin process's server key, PKCS#8 ML-DSA |
| `ADMIN_CLIENT_CA`      | The admin process's PEM bundle of trusted client CAs or certificates, each with an ML-DSA key |
| `KOUADM_HOME`          | The `kouadm` CLI's folder of profile folders, `kouadm` in the user config directory by default, read by the CLI only |
| `RUNNER_BACKEND`       | The worker's runner backend, `docker` by default or `local` for development only |
| `DOCKER_SOCKET`        | The worker's Docker Engine socket, `/var/run/docker.sock` by default |
| `CHECK_IMAGE`          | The worker's check runner image, `kourou-check` by default |
| `CHECK_SCRIPT`         | The worker's check script under the `local` backend, `runners/check/check.py` by default |
| `EXPORT_IMAGE`         | The worker's export runner image, `kourou-export-onnxruntime` by default |
| `EXPORT_SCRIPT`        | The worker's export script under the `local` backend, `runners/export/kourou_export/onnx_runtime.py` by default |
| `JOBS_DIR`             | The worker's jobs directory, `$TMPDIR/kourou-jobs` by default, on the filesystem of `JOBS_VOLUME` |
| `JOBS_VOLUME`          | The Docker volume the `docker` backend mounts per job, `kourou-jobs` by default |

## Deployment

- Production: Kubernetes through a Helm chart, and Docker Compose for small installs.
- Only the API is public; Postgres, the storage and the worker stay on a private network.
- The admin port's exposure is the operator's choice, and it should stay on a private network.
- Development: the devcontainer runs the Go toolchain, with Postgres and SeaweedFS as extra containers.
- Development: `postgres` hosts `kourou` (`DATABASE_URL`), `postgres-test` hosts `kourou_test` (`TEST_DATABASE_URL`) and `kourou_e2e` (`E2E_DATABASE_URL`).
- Development: SeaweedFS shares the devcontainer network, with S3 on port 3900, never forwarded to the host.

## Open questions

- How a serverless runner gets its inputs and returns its outputs with no network and no storage access.
- Fixed limits: download link lifetime, sample set size.

## Settled

- An unfinished upload's lifetime is chosen per upload, 24 hours by default and from 1 hour to 30 days.
- Received parts of unfinished uploads count toward used storage.
- An upload answers at once, and its model check runs later, its state read on the version.
- A version is one archive, and a check verdict is final.
- A runner reads `/in` and writes `/out` on a shared jobs volume, on Docker and, once built, on Kubernetes with a ReadWriteMany volume, see [ADR 0003](adr/0003-runner-jobs-volume.md).
- `RUNNER_BACKEND` picks the runner backend, `docker` by default.
- The admin API is its own Rust process over strict post-quantum mutual TLS, with no classical fallback, see [ADR 0004](adr/0004-admin-process-post-quantum-mtls.md).
