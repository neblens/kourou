# Database

This page explains how Kourou uses Postgres: why it has two schemas and three roles, how the services reach each other's data, and the rules a migration or a query must keep. Read it before writing either. The tables, functions and grants themselves are in the migrations, under `server/common/driver/postgres/migrations`.

Postgres is the only database Kourou supports, reached only from the Postgres driver, see [ADR 0001](../adr/0001-database-and-storage-drivers.md).

## Two schemas, two services

The API faces the public network and holds the storage credentials, while the admin process controls every client credential. Each one owns its own schema, `api` and `admin`, so a compromised API cannot touch client credentials or caps, and a compromised admin process cannot touch models.

No foreign key crosses the schemas. The `api` tables keep the organization ID that authentication returned, and that ID stays valid because organizations are never deleted.

## Roles

Each process connects with its own login and immediately switches to a `NOLOGIN` role that carries its privileges, while `admin migrate` connects as the database owner. A role gets exactly what its process needs, and nothing of the other schema but the functions it calls:

- **`kourou_api`** works on the `api` tables, without the rights it never needs: it cannot rewrite a subscription secret, nor delete an idempotency key.
- **`kourou_admin`** works on the `admin` tables. It can add and revoke an operator but never delete one, and write a storage location's credentials but never read them.
- **`kourou_devices`** reads no table but the migration history, and works through functions alone.

New functions are executable by no one until a migration grants them, so a function never leaks to a role by default. `roles_test.go` checks what each role can and cannot do.

The three roles belong to the cluster, so a dump leaves them out and a restore creates them first with `admin migrate roles`. The database users an install creates are in [set up the database](https://kourou.neblens.com/operate/guides/custom-deployment/set-up-the-database/).

## Functions across the schemas

The schemas share data only through `SECURITY DEFINER` functions, so a role never needs a table of the other schema. For example, the API checks a key with `admin.authenticate`, which returns the active service account with its organization's limits, and the devices API finds a build's file with `api.download_file`.

When you add or change one:

- Return only what the caller needs: `api.install_counts` and `api.install_lateness` return counts, never a name nor a job's error text, which can hold a webhook URL or a storage key.
- Give each process its own function where a shared one would let it act as another. The functions recording an instance hard-code the process name, so a compromised API cannot fake a devices row, and each API reads only its own key pair of a storage location.
- Give a new argument a default, as the instance verdicts have, so an instance of the previous release still works once the database is migrated.

The chunk route authenticates by upload link rather than by key, so it never calls `admin.authenticate`, and reads the organization's rate budgets with `admin.organization_rate_limits` instead.

Three functions run with the caller's rights instead. `admin.register_operator` does, so only a database login that can insert into the operators table can register an operator, see [the admin API](security.md#the-admin-api). `api.spend_rate_budgets` does because it stays inside the `api` schema, and so does `api.count_pending_notifications`, the trigger that keeps each subscription's `pending` counter as jobs come and go. That trigger is why `kourou_api` may update `pending`, and only that column, on `api.subscriptions`.

## Migrations

Both schemas share one migration history, kept in `admin.schema_migrations` and applied only by `admin migrate`. Each process checks at startup that the history is complete and not newer than its binary, and otherwise refuses to start. Down migrations keep the roles and the schemas.

A migration is either a pair of SQL files or a grant step, `.hcl` files holding key service policies, see [encryption at rest](security.md#encryption-at-rest). Both run in one version order:

- A grant step is recorded only once the key service accepted its policies.
- A pending one stops every process from starting, so `admin migrate up` and `reset` refuse without a master key before they change anything. `down` and `roles` need none, since rollback, backup and restore use them.
- Reverting one deletes only its history row, since the rights stay in the key service.

When you write a migration:

- Name the schema of every table and function you create, and grant it to the role that uses it.
- Leave the previous release's running processes working: during a rolling upgrade they serve on the new schema until they are replaced. No test checks this today.
- Never edit a migration your change did not create: add a new one, so every install upgrades in place.
- Give it a version that sorts after every released one. `admin migrate down --to <release>` identifies a release by its latest migration, and reverts everything after it.

In development, the `make migrate-*` targets run `admin migrate`, see [setup.md](../development/setup.md).

## Rules a query must keep

Each of these holds across several queries, so a new one must keep it too.

**Chunks.** An upload's claim on its one chunk, `receiving_until`, lives in Postgres rather than in memory, so it holds across API replicas, see [chunks](security.md#chunks).

**Protected versions.** A version's `protected` flag is read under a row lock on the version, so a protection racing a deletion resolves one way: the delete is refused, or the protection finds nothing. Deleting a version or a model locks it `FOR UPDATE`. Deleting a build locks it `FOR SHARE`, so two build deletions still run together while the protecting `UPDATE` waits. A new delete path takes the same lock before it reads the flag.

**Tag storage history.** `api.tag_storage_usage` keeps what each tag stores at the end of each month.

- Every change of stored bytes saves it in the same transaction, for each tag of the model and any tag the change made it lose.
- It counts stored builds only, never an upload in progress.
- It takes an advisory lock on the organization after the row locks, so two concurrent changes never save a stale level.
- A month without a row has the level of the latest earlier one.

**Tag limits and usage.** A tag and its limits are set in one transaction, so a refused limit leaves the tag unset. The bytes served for an organization and for its tags are saved in one too, so a refused save writes neither.

**Idempotency keys.** A [key](../product/concepts.md#idempotency-keys) is written in the same transaction as the object it names.

- The row stores a fingerprint of the validated request, so a replay compares requests rather than raw bodies.
- Its foreign keys cascade, so a key is forgotten with its object and nothing sweeps keys. A cascade runs with the table owner's rights, so the API role needs no `DELETE`.
- Two simultaneous creations with one key need no lock: the loser fails on a unique index or on a storage limit the winner just filled, rolls back, then finds the winner's key and answers it.

**Kept notifications.** `api.notifications` keeps every event 30 days for a [replay](../product/concepts.md#subscriptions-and-notifications).

- An event is kept in the same savepoint as its deliveries, so a failure to keep one never fails the change.
- It has no foreign key to subscriptions, so a subscription created later can replay it.
- A job's queue time is read from its `uuidv7` ID, and retries count from it, so a replayed notification retries from the replay, not from the event.

## Encrypted values and storage locations

`api.builds.data_key`, `api.subscriptions.wrapped_secret` and the credentials in `admin.storage_locations` hold wrapped values, see [encryption at rest](security.md#encryption-at-rest). A NULL `data_key` on a stored build means plaintext, from before v0.2 when an install could run without a master key. Such an install also holds its subscription secrets in plaintext until `admin migrate up` wraps them.

Canceling an upload clears its `data_key`: the row stays, and its key would otherwise block the [rollback](#migrations) of data keys and be rewrapped at every rotation.

`admin master-key rewrap` rewrites the wrapped values after the operator rotates the master key. It connects as the database owner, so no process role gains an `UPDATE` on `wrapped_secret`, and updates a value only if it still equals the one it read, so it is safe while the services run.

`api.builds.location` and `admin.organizations.storage_location` name a [storage location](../product/concepts.md#storage-locations) by its name rather than its ID, since a name is unique and never changes, and no foreign key crosses the schemas. Downloads, resumed uploads, cancels and removals use the location their build or job recorded, and never fall back to the default one.

An organization changes location only while it has no stored build and no unfinished upload. An expired upload counts until the sweep cancels it, since its parts are still in the bucket. Canceled uploads and files waiting for removal do not, since each removal keeps its own location.

Two races are settled in Postgres:

- **An upload start against a change of location.** The change takes an advisory lock on the organization in exclusive mode, then counts the builds. The upload takes it in shared mode as it writes the build, then reads the location again. Either the change sees the build and is refused, or the upload sees the new location and is refused with a conflict to retry.
- **An attach against a deletion of the location.** The deletion locks the location's row before it lists what uses it, and the attach needs that row for its foreign key. Either the deletion sees the attachment and is refused, or the attach finds no location.

An upload therefore never starts in a location being deleted: it starts only where its organization is attached, and that cannot change under its lock.

Some rollbacks are refused, since the previous release could not read what is stored or would look for it in the default location: while an encrypted build or a wrapped secret remains, while a build, an upload or a pending removal is in a named location, and while an organization is attached to one. Rolling back the migration that added storage locations drops every declaration.

## Rate budgets

`api.rate_budgets` holds the service account and organization [rate budgets](security.md#rate-limits), so every services API replica spends the same ones. A row is a budget's name and the time it is full again.

- The table is unlogged, since each counted request writes it and must not wait for a disk flush. A crash only makes budgets start full.
- Only the database clock counts, so replicas whose clocks differ still agree. It is read after the row locks, so a budget that refilled while a request waited its turn lets it pass.
- Rows are inserted and locked in name order in one statement, so two requests naming the same budgets never deadlock, and simultaneous first requests all count.
- The rate is part of a row's name, so a changed rate starts full.
- The function always uses the cached plan, since Postgres would otherwise plan its statements again on most calls, on the path of every request.
- The cleanup of full rows skips locked ones, so it never waits for a request being counted.
