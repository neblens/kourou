# 0008. Cloud credentials are kept in the database, behind an encrypt-only admin token

## Status

Accepted.

## Context

- An install keeps every build in one bucket, while a client may want its models kept in its own cloud account.
- Each further bucket needs its own credentials, added while Kourou runs.
- The admin process takes those credentials in and never needs to use them.

## Decision

- An operator declares each [storage location](../product/concepts.md#storage-locations) through the admin API, and it is kept in `admin.storage_locations`, see [database.md](../architecture/database.md#encrypted-values-and-storage-locations).
- With a master key, its key pairs are encrypted by the same key as builds, see [ADR 0007](0007-build-encryption-at-rest.md). Without one, they are stored in plaintext.
- The admin process's key service token reads the key and encrypts, never decrypts, and its database role cannot select the credentials, see [security.md](../architecture/security.md#storage-location-credentials).
- Rejected: environment variables, since each new client would need a configuration change and a restart, and Compose passes variables one name at a time.
- Rejected: an external secret store, since it is one more service to run.

## Consequences

- Without a master key, client cloud credentials sit in plaintext in Postgres and its dumps.
- Dumps taken before encryption was turned on still hold them in plaintext.
- Neither the admin API nor the admin process can read a credential back, only replace it.
- Bucket, region and endpoint stay readable, so an operator can list them.
