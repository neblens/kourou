# Database

This page explains how Kourou uses Postgres: why it has two schemas, the roles that guard them, the functions through which the services reach each other's data, and the rules for writing a migration. Read it before writing a migration or a query that crosses a schema. The tables, roles and grants themselves are in the migrations, under `server/common/driver/postgres/migrations`.

Postgres is the only database Kourou supports, reached only from the Postgres driver, see [ADR 0001](../adr/0001-database-and-storage-drivers.md).

## Two schemas, two services

The API and the admin process have very different privileges: the API faces the public network and holds the storage credentials, while the admin process controls every client credential. Each one owns its own schema, `api` and `admin`, so a compromised API cannot touch client credentials or caps, and a compromised admin process cannot touch models.

No foreign key crosses the schemas. The `api` tables keep the organization ID that authentication returned, and that ID stays valid because organizations are never deleted.

## Roles

Each process connects with its own login and immediately switches to a `NOLOGIN` role that carries its privileges, while `admin migrate` connects as the database owner. The roles give each process exactly what it needs and nothing of the other schema but the functions it calls:

- `kourou_api` reads and writes the `api` tables except the monthly download totals, which only the functions below reach, the monthly download bytes per tag, which it can only read, the monthly stored bytes per tag, which it can read, insert and update but never delete, and the idempotency keys, which it can only read and add, reads the migration history, and may run `admin.authenticate`, `admin.organization_rate_limits`, `admin.service_account_active` and `admin.max_pending_notifications` and `admin.max_replay_notifications` and `admin.record_api_instance` and `admin.forget_api_instance` and `admin.api_storage_location` and `admin.has_wrapped_locations` and `admin.organization_location` and `admin.storage_location_names` and nothing else in `admin`, and may update only `pending` on `api.subscriptions`, the counter the `api.jobs` trigger keeps. It also reads and writes `api.rate_budgets` and may run `api.spend_rate_budgets`, see [rate budgets](#rate-budgets).
- `kourou_admin` reads and writes the `admin` tables, including the install instances (the registered operators it can only add and revoke, never delete, and the [storage locations](#storage-locations), whose credentials it can write but never read), and may run `api.used_storage`, `api.downloaded_bytes`, `api.notification_retries`, `api.install_counts`, `api.install_lateness` and `api.storage_location_organizations` and `api.organization_builds` and nothing else in `api`, plus `admin.has_wrapped_locations`.
- `kourou_devices` reads no table but the migration history, and may run `api.download_file`, `api.add_downloaded_bytes`, `api.add_tag_downloaded_bytes`, `api.tag_download_limits`, `api.downloaded_bytes`, `admin.service_account_active`, `admin.download_limit`, `admin.record_devices_instance`, `admin.forget_devices_instance` and `admin.devices_storage_location` and nothing else.
- New functions are executable by no one until a migration grants them, so a function never leaks to a role by default.
- The three roles belong to the cluster, so a dump leaves them out and a restore creates them first with `admin migrate roles`, whose list a test checks against the migrations' grants.

The database users an install creates are in [set up the database](https://kourou.neblens.com/operate/guides/custom-deployment/set-up-the-database/).

## Functions across the schemas

The schemas share data only through `SECURITY DEFINER` functions, so a role never needs a table of the other schema. They are ordinary migration code, shipped and upgraded together with everything else:

- **`admin.authenticate`**: the API checks a key, current or previous until its grace ends, and gets the active service account with its organization's size cap, storage limit and rate budgets.
- **`admin.organization_rate_limits`**: the API reads an organization's rate budgets on the chunk route, which authenticates by upload link rather than by key and so never calls `admin.authenticate`. A budget is a request count and a period in seconds per family, both NULL when the organization has none, and a check constraint refuses one half set or a non-positive value.
- **`admin.service_account_active`**: the API and the devices API check, on every request, that the service account named by a signed link is not withdrawn, see [signed links](security.md#signed-links).
- **`admin.max_pending_notifications`**: the API reads an organization's cap of pending notifications per subscription when it queues a notification, 100 or more, or null when the organization has none of its own and the API applies the install default it read at startup.
- **`admin.max_replay_notifications`**: the API reads an organization's replay batch when it replays, 1 or more, or null when the organization has none of its own and the API applies the default of 1,000, which Go binds into the query.
- **`admin.download_limit`**: the devices API reads an organization's monthly download limit when a download starts, see [download usage and limits](https://kourou.neblens.com/operate/guides/limits/storage-and-download-limits/#monthly-downloads).
- **`admin.record_api_instance`, `admin.forget_api_instance`, `admin.record_devices_instance` and `admin.forget_devices_instance`**: each API instance and each devices instance upserts its hostname, version, masked configuration and [master key token verdict](security.md#encryption-at-rest) into `admin.install_instances`, keyed by process and instance, and deletes its row on a clean stop, so the install diagnostic can list them. There is one pair per role with the process name hard-coded, so a compromised API cannot fake a devices row. `started_at` is set on the first insert only and `seen_at` on every record. The admin process writes its own rows directly, and its record also deletes the rows of every process unseen for a day. The services API also records its [storage location verdict](security.md#storage-location-checks). Each verdict argument defaults to NULL, so an instance of the previous release, which does not pass it, still records itself once the database is migrated.
- **`api.used_storage`**: the admin process reports an organization's usage, through the one view that counts used storage, see [storage and limits](https://kourou.neblens.com/operate/guides/limits/storage-and-download-limits/#storage).
- **`api.downloaded_bytes`**: the admin process and the devices API read an organization's downloaded bytes for a month.
- **`api.notification_retries`**: the API and the admin process read an organization's notification retry count, 14 when its `api.notification_settings` row does not exist.
- **`api.install_counts`**: the admin process counts the models, uploads and pending `notify-upload` jobs of the whole install for its diagnostic, which reports only counts and never a name.
- **`api.install_lateness`**: the admin process counts, for its diagnostic, the jobs due before `late_before` whose organization runs no job of their kind, so a busy organization's backlog never reads as stopped runners, the failing `purge-files` jobs, the unfinished uploads expired before `late_before` and the notifications older than `purge_before`, which is `late_before` minus the 30 days they are kept. It returns counts only, never a job's error text, which can hold a webhook URL or a storage key.
- **`api.download_file`**: the devices API finds a build's file from its organization, model, version and build, without reading any table, and gets the model's tags as one JSON object, so it learns them in the read it already makes when a download starts. It also returns the build's storage location and its wrapped `data_key`, NULL for a build stored in plaintext.
- **`admin.api_storage_location` and `admin.devices_storage_location`**: the API and the devices API read a named storage location's bucket, region, endpoint and their own key pair, never the other's.
- **`admin.has_wrapped_locations`**: the API and the admin process learn whether any location holds an encrypted key pair, see [storage location credentials](security.md#storage-location-credentials).
- **`api.storage_location_organizations`**: the admin process lists the organizations with files in a location, to refuse its deletion.
- **`admin.organization_location`**: the API reads the name and region of the [location an organization is attached to](#organizations-and-their-storage-location), both NULL for the default one.
- **`admin.storage_location_names`**: the services API lists the ID and name of every location, to [check each one](security.md#storage-location-checks).
- **`api.organization_builds`**: the admin process counts an organization's stored builds and unfinished uploads, to refuse a change of its location.
- **`api.add_downloaded_bytes`**: the devices API records the bytes it served for an organization and month.
- **`api.add_tag_downloaded_bytes`**: the devices API records the bytes it served for an organization, tag key, tag value and month, into `api.tag_download_usage`, which the API reads for the tag routes. The devices API saves it in the same transaction as the organization's bytes, so a refused save writes neither.
- **`api.tag_download_limits`**: the devices API reads, for an organization, a month and the tags it names, the download limit and the month's saved bytes of those that carry a limit, only `kourou_devices` may run it. A tag's limits live in `api.tag_limits`, where `-1` means unlimited for `storage_limit` and `download_limit`, a row exists only while one of the two is limited and is deleted when both are lifted, and the storage check ignores `-1`. The postgres driver sets a tag and its limits in one transaction, so a refused limit leaves the tag unset.

`admin.register_operator` is not `SECURITY DEFINER`: it runs with the caller's rights, so only a database login that can insert into the operators table can register an operator, see [the admin API](security.md#the-admin-api). The API and devices roles have no access to operators at all. `api.spend_rate_budgets` is not `SECURITY DEFINER` either: it stays inside the `api` schema, so the caller's rights are enough, see [rate budgets](#rate-budgets).

## Migrations

Both schemas share one migration history, kept in `admin.schema_migrations` and applied only by `admin migrate up|down|reset`: the API and the devices process have no `migrate` command. Each process checks at startup that the history is complete and not newer than its binary, and otherwise refuses to start and tells the operator to run `admin migrate up`. Down migrations keep the roles and the schemas.

A migration is either a pair of SQL files or a grant step, `.hcl` files holding key service policies, see [encryption at rest](security.md#encryption-at-rest). Both run in one version order:

- A grant step holds only the policies it changes, one file each among `api`, `devices`, `rewrap` and `admin`, and one with none is refused.
- A grant step is recorded only once the key service accepted its policies.
- Without a master key it stays pending, which stops only a process that has one from starting.
- Reverting one deletes only its history row, since the rights stay in the key service.

`admin migrate down --to <release>` relies on a release being identified by its latest migration version, and on each release's migrations being a prefix of the next one's.

`admin migrate` sends each login password as a SCRAM-SHA-256 verifier computed in the process, so no clear password reaches a statement log, and it refuses a password that is not printable ASCII.

An upload row carries `receiving_until`, the deadline of the one chunk its build is receiving, and the claim lives in Postgres rather than in memory so it holds across API replicas, see [chunks](security.md#chunks).

`api.notifications` keeps every notification of an organization for 30 days so it can be replayed, see [concepts](../product/concepts.md#subscriptions-and-notifications):

- A row is the event and, for a model delete, the deleted tags, written in the same savepoint as the notification itself, so a failure to keep one never fails the change.
- It has no foreign key to subscriptions, so deleting a subscription keeps its notifications, and a subscription created later can replay them.
- It is indexed on `(organization_id, created_at, id)` for a replay and on `created_at` for the purge.
- `kourou_api` has `SELECT, INSERT, DELETE`, the delete being the purge, see [the API process](overview.md#api).

The job queue claims by `run_after, id`. A job's queue time is read from its `uuidv7` id rather than stored, and a notification's retries count from it, so a replayed notification retries from when the replay queued it, not from when the event happened.

`api.tag_storage_usage` keeps, per organization, tag key, tag value and UTC month, the bytes the tag stores, read for the tag routes' `months`. Only `kourou_api` reaches it, since the devices API never changes what is stored:

- The postgres driver saves it in the same transaction as every change of stored bytes: a build stored or deleted, a version or model deleted, a tag set, replaced or removed.
- It saves the month's level for each tag of the model, plus any tag the change made it lose, counting stored builds only (the sum of `builds.size`), never an upload in progress.
- It takes a `pg_advisory_xact_lock` keyed on the organization, after the row locks, so two concurrent changes never save a stale level.
- A row is the level at the end of its month, so a month's stored bytes is the latest row at or before it, and 0 before any row.
- The migration seeds the month of the upgrade with each tag's current stored bytes.

A version's `protected` flag is checked under a row lock on the version, so a protection racing a deletion resolves one way: either the version is protected and the delete is refused, or it is deleted and the protection finds nothing. Deleting a version or a model locks the version `FOR UPDATE`, and deleting a build locks it `FOR SHARE`, so two build deletions still run together while the protecting `UPDATE` waits for them. A new delete path must take the same lock before it reads the flag.

An idempotency key, the header a client sends to retry a creation safely (see [concepts](../product/concepts.md#idempotency-keys)), is a row of `api.idempotency_keys`, written in the same transaction as the model, version or build it names:

- The primary key `(organization_id, key)` is the scope: two organizations never conflict, and any service account of one organization finds the same object.
- The row stores a SHA-256 fingerprint of the validated request, so a replay compares requests rather than raw bodies, and the object it points to, answered as it is now.
- Foreign keys to the model, version and build cascade on delete, so a key is forgotten with its object or a parent, and nothing sweeps keys.
- `kourou_api` has `SELECT, INSERT` and no `DELETE`: a cascade runs with the table owner's rights, so the role needs none, and the API can never drop a key on its own.
- Two simultaneous creations with one key need no lock of their own: the loser fails on a unique index, the name's, the build's or the key's, or on a storage limit the winner just filled, rolls back, then finds the winner's key and answers it.

When you write a migration:

- Name the schema of every table and function you create, and grant it to the role that uses it, since new functions grant `PUBLIC` nothing.
- Never edit a migration your change did not create: add a new one, so every install upgrades in place.
- Give a new migration a version that sorts after every released one, since a rollback to a release reverts everything after that release's latest version.

In development, the `make migrate-*` targets run `admin migrate`, see [setup.md](../development/setup.md).

## Builds and their data keys

`api.builds.data_key` holds the build's data key wrapped by the operator's master key, see [encryption at rest](security.md#encryption-at-rest). It is NULL for a build stored in plaintext, which is every build stored before encryption was turned on. Canceling an upload clears it, since the row stays and its key would otherwise prevent the operator from turning encryption off. The devices role receives it only through `api.download_file`, which the migration recreated to return it.

`api.builds.location` names the [storage location](../product/concepts.md#storage-locations) holding the build's file, `default` for the default one. It holds the name rather than an ID, since a name is unique and never changes and no foreign key crosses the schemas. Downloads, resumed uploads, cancels and removals use that location and never fall back to the default one. Rolling back its migration is refused while a build, an upload or a pending file removal is in a named location, since the previous release would look for it in the default one.

## Subscriptions and their wrapped secrets

`api.subscriptions.wrapped_secret` holds the subscription's signing secret wrapped by the operator's master key, see [encryption at rest](security.md#encryption-at-rest). `secret` is NULL then, and a check constraint keeps exactly one of the two set. A subscription created without a master key keeps its plaintext `secret` until the next `admin migrate up` with a master key driver, which wraps it.

Rolling back the migration is refused while any secret is wrapped, as for encrypted builds, since the plaintext cannot be restored without the key service.

## Storage locations

`admin.storage_locations` holds the named S3 buckets an operator declares, see [concepts](../product/concepts.md#storage-locations). The services API's key pair and the devices API's each have a plaintext column and a wrapped one, and a check constraint keeps exactly one of the two set, see [storage location credentials](security.md#storage-location-credentials).

- `kourou_admin` inserts and deletes rows, selects every column except the four credential ones, and updates only those four.
- `kourou_api` and `kourou_devices` have no access to the table, and each reads its own key pair through a [function](#functions-across-the-schemas).
- A location cannot be deleted while it holds a stored build, an unfinished upload or a file waiting for removal, or while an organization is attached to it.
- Rolling back its migration drops the table and every declaration, wrapped or not.

## Organizations and their storage location

`admin.organizations.storage_location` holds the name of the location an organization is [attached](../product/concepts.md#storage-locations) to, NULL for the default one. Its foreign key is on the name rather than the ID, since the name is what `api.builds.location` records, and it is unique and never changes.

The location can change only while the organization has no build, meaning no stored build and no unfinished upload. An expired upload counts until the sweep cancels it, since its parts are still in the bucket. Canceled uploads and files waiting for removal do not count, since each removal keeps its own location.

Two races are settled in Postgres:

- **An upload start against a change of location.** The change takes an advisory lock keyed on the organization in exclusive mode, then counts the builds. The upload takes it in shared mode as it writes the build, then reads the location again. Either the change sees the build and is refused, or the upload sees the new location and is refused with a conflict to retry.
- **An attach against a deletion of the location.** The deletion locks the location's row before it lists what uses it, and the attach needs that row for its foreign key. Either the deletion sees the attachment and is refused, or the attach finds no location.

An upload therefore never starts in a location being deleted: it starts only where its organization is attached, and that cannot change under its lock.

Rolling back the attachment's migration is refused while any organization is attached, since the previous release would send its next builds to the default location.

## Rate budgets

`api.rate_budgets` holds the service account and organization [rate budgets](security.md#rate-limits), so every services API replica spends the same ones. A row is a budget's name and `full_at`, the time it is full again, and `api.spend_rate_budgets` counts one request against all the budgets named, or against none when one refuses.

The table is unlogged because each counted request writes it, so it must not wait for a disk flush. A crash loses the counts, which only makes budgets start full.

Only the database clock counts, so replicas whose clocks differ still agree. The function reads it after it holds the row locks, so a budget that refilled while a request waited its turn lets it pass. It inserts and locks the rows in name order in one statement: two requests naming the same budgets never deadlock, and simultaneous first requests all count.

- The rate is part of a row's name, so a changed rate starts full.
- The function always uses the cached plan (`plan_cache_mode`), since Postgres would otherwise plan its statements again on most calls, on the path of every request.
- Every 10 minutes the services API deletes the rows that are full again, skipping locked ones, so the cleanup never waits for a request being counted.

## Rewrapping after a master key rotation

`admin master-key rewrap` rewrites `api.builds.data_key`, `api.subscriptions.wrapped_secret` and the wrapped credentials of `admin.storage_locations` after the operator rotates the master key, see [encryption at rest](security.md#encryption-at-rest). It connects as the database owner, like `admin migrate`, so no process role gains an `UPDATE` on `wrapped_secret`. It updates a value only if it still equals the one it read, so a concurrent change wins and the run is safe while the services run.
