# 0002. Job queue in a Postgres table behind `job.Queue`

## Status

Accepted.

## Context

- The removal of files from the storage, the only job kind today, runs apart from the request that asks for it, and check and export jobs are meant to return in a later cycle.
- A file removal that fails or is interrupted must be retried, or the file stays in the bucket for good.
- An install needs only a Postgres database, one bucket and an admin key, so a queue service is one more thing to host.
- The architecture first planned the table with no queue interface in front of it.

## Decision

- Jobs live in one Postgres `jobs` table, each with a kind, an organization and a JSON payload.
- A job is enqueued in the same transaction as the change that needs it, so neither exists without the other.
- A consumer claims one job of the kinds it handles with `FOR UPDATE SKIP LOCKED`.
- A claim pushes the job's `run_after` forward by a lease, the only lock a running job holds, and its consumer renews it while the handler runs.
- A consumer that cannot renew its claim cancels the handler and records no outcome, so the job returns when the lease expires.
- Delivery is at least once, so every handler is idempotent.
- A failed job is retried after 10 seconds, doubling up to 24 hours, with no attempt limit, and keeps its last error.
- A finished job's row is deleted.
- Consumers reach the table through the `job.Queue` interface the `job` package declares, like every other driver.
- Enqueuing stays inside `driver/postgres`, the only place holding the transaction of the change.

## Consequences

- No queue service to deploy, and the queue is backed up and restored with the database.
- A job never runs for a change that rolled back, and a committed change never loses its job.
- A slow handler keeps its claim and a loop for as long as it runs, so a job's work stays bounded: a `purge-files` job carries at most 100 files.
- A handler has no deadline, since a `purge-files` job cut short restarts at its first file and a slow bucket would then never finish.
- A job that always fails is retried forever, at most 24 hours apart, visible only through its `attempts` and `last_error`.
- Consumers poll, so a job waits up to one polling interval before it starts.
- Another queue is one new `job.Queue` implementation, but enqueuing in the change's transaction ties producers to Postgres.
