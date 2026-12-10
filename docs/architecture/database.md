# Database

This page explains how Kourou uses Postgres: why it has two schemas, the roles that guard them, the functions through which the API and the admin process reach each other's data, and the rules for writing a migration. Read it before writing a migration or a query that crosses a schema. The tables, roles and grants themselves are in the migrations, under `server/common/driver/postgres/migrations/<schema>`.

Postgres is the only database Kourou supports, reached only from the Postgres driver, see [ADR 0001](../adr/0001-database-and-storage-drivers.md).

## Two schemas, two services

The API and the admin process have very different privileges: the API faces the public network and holds the storage credentials, while the admin process controls every client credential. Each one owns its own schema, `api` and `admin`, so a compromised API cannot touch credentials or caps, and a compromised admin process cannot touch models.

No foreign key crosses the schemas, so each service can migrate its own without locking or breaking the other. The `api` tables keep the organisation ID that authentication returned, and that ID stays valid because organisations are never deleted.

## Roles

Each process connects with its own login and immediately switches to a `NOLOGIN` role that carries its privileges, while `migrate` stays the database owner. The roles give each process exactly what it needs and nothing of the other schema but one function:

- `kourou_api` reads and writes the `api` tables, and may run `admin.authenticate` and `admin.service_account_active` and nothing else in `admin`.
- `kourou_admin` reads and writes the `admin` tables, and may run `api.used_storage` and `api.downloaded_bytes` and nothing else in `api`.
- `kourou_devices` reads no table, and may run `api.download_file`, `api.add_downloaded_bytes`, `api.downloaded_bytes`, `admin.service_account_active` and `admin.download_limit` and nothing else.
- New functions are executable by no one until a migration grants them, so a function never leaks to a role by default.

Kourou recommends, but never checks, four database users: the owner, and one login per process. How to create them is in [deployment.md](../operations/deployment.md#database-users).

## The contracts between the services

The two services upgrade independently, so they share data only through `SECURITY DEFINER` functions, each with a strict rule for how it may change.

**`admin.authenticate`** is how the API checks a key. It returns the active service account with its organisation's size cap and storage limit. Change it only by adding columns, so the previous API version still reads it.

**`api.used_storage`** is how the admin process reports an organisation's usage, through the one view that counts used storage, see [storage and limits](../product/concepts.md#storage-and-limits). Change it only by adding a new function.

**`admin.download_limit`** is how the devices API reads an organisation's monthly download limit when a download starts, see [download usage and limits](../product/concepts.md#download-usage-and-limits). Change it only by adding a new function.

**`api.downloaded_bytes`** is how the admin process reports an organisation's downloaded bytes for a month, from the totals the API flushes. Change it only by adding a new function.

**`admin.service_account_active`** is how the API and the devices API check, on every request, that the service account named by a signed link is not withdrawn, see [signed links](security.md#signed-links). Change it only by adding a new function.

**`api.download_file`** is how the devices API finds a build's file from its organisation, model, version and build, without reading any table. Change it only by adding a new function.

**`api.add_downloaded_bytes`** is how the devices API records the bytes it served for an organisation and month, now that the API role no longer writes download usage. Change it only by adding a new function.

The devices API has no schema, so no migrations of its own: the `kourou_devices` role is created if missing by a migration in each of the other two schemas, and it is granted `api.downloaded_bytes` and `admin.download_limit` as well. Like the API and the admin process, it refuses to start until both schemas hold the contracts it calls.

Each service refuses to start until the other schema holds the contract it calls, and while one of its own migrations is pending, so a process never runs against a schema it does not understand.

## Migrations

Each schema has its own migrations, applied only by its own binary (`api migrate`, `admin migrate`), so the API and the admin process upgrade without each other. Down migrations keep the roles and the schemas.

When you write a migration:

- Name the schema of every table and function you create, and grant it to the role that uses it, since new functions grant `PUBLIC` nothing.
- Never edit a migration that has already shipped: add a new one, so every install upgrades in place.
- Keep the contracts above backward compatible.

In development, the `make migrate-*` targets run both binaries' migrations, see [setup.md](../development/setup.md).
