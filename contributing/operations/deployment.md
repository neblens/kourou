# Deployment

This page is for contributors changing what an install needs. The operator procedures are published on the docs site, in the [operator guides](https://kourou.neblens.com/operate/overview/): requirements, images, keys and certificates, database users, storage, the Compose file, the proxy, upgrades and backups. A change to what an install needs updates those pages, `cli/kouadm/cmd/compose.yaml` and `.devcontainer/compose.yaml` in the same change. This page keeps the reasons behind the install's shape and the facts a contributor must preserve.

## Requirements

An install needs one Postgres database (version 18 or later, for `uuidv7()`), one S3 bucket or one directory, a link key pair and the admin TLS certificates, and nothing else. Keeping the list that short is deliberate: a customer self-hosts Kourou in their own cloud, and every extra service is one more thing they must run and secure.

- Small installs run on one Docker host with `cli/kouadm/cmd/compose.yaml`, which bundles Postgres and the `fs` driver, and which `kouadm compose init` embeds and writes with its secrets and `kouadm compose update` rewrites on upgrade, so the file always matches the operator's `kouadm` release; larger installs are meant to run on Kubernetes through a Helm chart, see the [roadmap](../product/overview.md#roadmap).
- The Compose file runs `admin migrate up` as a one-shot service before the three processes start, passing it the three login passwords from `.env`.
- The Compose `kourou` network has a fixed subnet, so a proxy can pin an address on it and `TRUSTED_PROXIES` names that one address, never the subnet, since any container on the network could otherwise forge a client IP.
- The devices port binds every address unless `DEVICES_ADDRESS` narrows it, which an install with a proxy as its only entry point sets to loopback.
- The published images run as uid and gid 65532 with no shell, so a storage directory and the key files must belong to that user, since the `fs` driver writes files readable by their owner only, see [storage](../architecture/overview.md#storage).

## Releases

- Every image is tagged with the release tag as written, and `latest` always points to the highest stable `vX.Y.Z` release, see [releasing](../development/codebase.md#releasing).
- Each release run recomputes `latest` from the list of releases, rather than from its own tag, so runs that overlap or finish out of order still agree.

## Database users

Four database users carry the [schema split](../architecture/database.md) through to the connection: the database owner, used only by `admin migrate`, and one login per process, each a member of its process's `NOLOGIN` role, which it switches to when it connects.

- `admin migrate up` creates or updates each login whose password it is given, after the migrations, so an install never runs hand-written SQL, and leaves a login alone when its password is unset.
- Kourou recommends the four users but does not check them: a login able to act as the owner or as another process, through `SET ROLE`, gets those rights too.
- The role names are cluster-wide, and a second install's `admin migrate up` would reset the first one's passwords, so an install needs its own Postgres cluster.
- The three processes upgrade together, with downtime, since each refuses to start while the migration history is incomplete or newer than its binary, see [database](../architecture/database.md#migrations).

## Keys and certificates

- Link keys from elsewhere must be PKCS#8 PEM for the private key and PKIX PEM for the public one, and an ML-DSA admin key from elsewhere must be PKCS#8 seed-only, generated with `-provparam ml-dsa.output_formats=seed-only`.
- Every certificate `kouadm certs` issues carries a seed-only ML-DSA-65 key in a file of mode 0600, valid ten years for the CA and one year by default for the server and an operator, who renews with `kouadm operators renew`.
- The server certificate has no renewal command and no hot reload: move the old files away, run `kouadm certs server` again and restart the admin process, which logs a warning from 30 days before it expires.
- The admin process reads its certificates at startup only and has no CRL, but a CA signature is necessary, not sufficient: on every request it checks that the certificate's operator is registered and not revoked, so revoking an operator needs no change to `ADMIN_CLIENT_CA` and no restart, see [security](../architecture/security.md).
## Storage

- The operator creates the bucket or the directory, since the services API never does: at startup it checks that the bucket exists and that its credentials can use it (`s3:ListBucket`), or that the directory exists and is writable, and stops otherwise, while it still creates what it stores inside. `kouadm compose init` already creates `storage/`.
- The devices process never creates or checks the bucket or the directory, so wrong devices credentials show only on the first download, as a logged server error.

## Backups

- The [operator guides](https://kourou.neblens.com/operate/guides/install/back-up-and-restore-a-compose-install/) list an install's whole state, so new state lands there and in `kouadm compose backup` in the same change.
- `kouadm compose backup` and `restore` drive a Compose install's own Postgres through `docker compose`, while a custom install gets a documented procedure, since it already has its own Postgres and storage tools.
- A backup taken while the services API runs can restore a build whose file the [`purge-files` job](../architecture/overview.md#job-queue) has since deleted, which downloads as `404`.
