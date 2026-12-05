# 0001. Database and storage drivers behind domain interfaces

## Status

Accepted.

## Context

- Domain packages took a concrete `*pgxpool.Pool` and S3 bucket, so every rule was tied to one database and one storage.
- Customers self-host Kourou, and the storage they run varies more than the database.

## Decision

- Each domain package declares the `Repository` it needs, and `model` also declares the `Storage` it needs.
- Drivers implement them: `driver/postgres` holds every SQL query and the migrations, `driver/storage/s3` holds every S3 call, and `driver/storage/fs` holds every filesystem call.
- Drivers import domain packages for their types and errors, and domain packages never import a driver, pgx or the AWS SDK.
- Drivers translate their errors into domain errors, such as no rows into `ErrNotFound`.
- Postgres is the only database driver, with no setting to pick one.
- Storage is S3-compatible or a filesystem directory, picked by `STORAGE_DRIVER`.
- `api` takes the domain interfaces and never imports a driver, so it serves any implementation.
- `server/api/cmd/api` opens the drivers, refuses pending migrations, and passes the interfaces to `api`.

## Consequences

- A new storage backend is one new package implementing `model.Storage`, plus its case in `storage.Open`.
- Each binary and test harness repeats the few lines opening the drivers.
- Domain rules read without SQL or S3 calls in the way.
- Tests still run against real Postgres and SeaweedFS through the drivers, with no fakes.
- Every interface has one implementation today, a cost accepted so the drivers stay swappable.
