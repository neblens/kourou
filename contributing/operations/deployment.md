# Deployment

This page describes what a real Kourou install needs and how to run it: the services it depends on, the network around it, the database users, upgrades and the admin certificates. Contributors maintain it as the contract an operator relies on, so a change to what an install needs lands here in the same change. Every environment variable is listed in [configuration.md](../reference/configuration.md), and what each component does is in the [architecture overview](../architecture/overview.md).

## Requirements

An install needs one Postgres database (version 18 or later, for `uuidv7()`), one S3 bucket or one directory, a link key pair and the admin TLS certificates, and nothing else. Keeping the list that short is deliberate: a customer self-hosts Kourou in their own cloud, and every extra service is one more thing they must run and secure.

- Small installs run on one Docker host with `cli/kouadm/cmd/compose.yaml`, which bundles Postgres and the `fs` driver, and which `kouadm compose init` embeds and writes with its secrets and `kouadm compose update` rewrites on upgrade, so the file always matches the operator's `kouadm` release; larger installs are meant to run on Kubernetes through a Helm chart, see the [roadmap](../product/overview.md#roadmap).
- The `fs` storage driver suits small single-host installs; the `API_STORAGE_DIR` directory must belong to the API's user, since the driver writes files readable by their owner only, see [storage](../architecture/overview.md#storage), and the devices process must be able to read it. The published images run as uid and gid 65532, so in them the directory must belong to that user.

## Images

Each release publishes one image per process, `ghcr.io/neblens/kourou-api`, `kourou-devices` and `kourou-admin`, for `linux/amd64` and `linux/arm64`. How a release is cut is in [codebase](../development/codebase.md#releasing).

- Every image is tagged with the release tag as written, such as `v1.2.0`, so pin that tag rather than `latest`.
- `latest` always points to the highest stable `vX.Y.Z` release, so a patch release of an older line never moves it, and a prerelease moves it only once switched to a full release.
- Each release run recomputes `latest` from the list of releases, rather than from its own tag, so runs that overlap or finish out of order still agree.
- The images have no shell, and the admin image runs `admin migrate` like the binary, see [upgrades](#upgrades).

## Network

Every byte between clients and the storage passes through the API or the devices API, so those are the only components that face a network clients reach.

- Only the devices port needs to be public, for the devices that download with a link.
- The services port serves clients with a key, and the pipelines and fleet platforms that call it may reach it privately or publicly, as the operator chooses.
- Postgres and the storage stay on a private network, never reachable from outside.
- The admin port's exposure is the operator's choice, and it should stay on a private network too.
- The admin process has no `/healthz`, so health probes use a TCP check on its port.
- Behind a proxy, list it in `API_TRUSTED_PROXIES` and `DEVICES_TRUSTED_PROXIES`, or every client shares its rate-limit budget, see [rate limits](../reference/configuration.md#rate-limits).
- The proxy maps one prefix to each surface and strips only that prefix, such as `apis.neblens.com/kourou/services` to the services port and `apis.neblens.com/kourou/devices` to the devices port, since Kourou serves `/v1`.
- Set `API_DEVICES_URL` to the public devices root, such as `https://apis.neblens.com/kourou/devices`.
- A download link is 3485 bytes plus the length of `API_DEVICES_URL`, so the proxy must accept request lines of that size.

Why the admin process is locked down this tightly is explained in [security](../architecture/security.md).

## Database users

Four database users carry the [schema split](../architecture/database.md) through to the connection, each handed only to what needs it:

| User                   | Used by              | Can                                                                                                                         |
| ---------------------- | -------------------- | --------------------------------------------------------------------------------------------------------------------------- |
| the database owner     | `admin migrate` only | create and change the schemas                                                                                               |
| `kourou_admin_login`   | the admin process    | read and write the `admin` tables, run `api.used_storage` and `api.downloaded_bytes`                                        |
| `kourou_api_login`     | the API              | read and write the `api` tables, read the migration history, run `admin.authenticate` and `admin.service_account_active`    |
| `kourou_devices_login` | the devices process  | read no table but the migration history, run only the functions it calls, see [database](../architecture/database.md#roles) |

To set them up:

1. Apply the migrations as the database owner, by setting `MIGRATE_DATABASE_URL` to the owner's URL and running `admin migrate up`. The owner needs `CREATEROLE` unless the `kourou_api`, `kourou_admin` and `kourou_devices` roles already exist, since the migrations create them.
2. Set `MIGRATE_API_PASSWORD`, `MIGRATE_DEVICES_PASSWORD` and `MIGRATE_ADMIN_PASSWORD` for that run, and `admin migrate up` creates or updates each login with its password and grants it its role. Or, as the role that created them, a superuser, or a role granted them `WITH ADMIN OPTION`, create one login role per process yourself:

   ```sql
   CREATE ROLE kourou_api_login LOGIN PASSWORD '...' IN ROLE kourou_api;
   CREATE ROLE kourou_devices_login LOGIN PASSWORD '...' IN ROLE kourou_devices;
   CREATE ROLE kourou_admin_login LOGIN PASSWORD '...' IN ROLE kourou_admin;
   ```

3. Set `API_DATABASE_URL` to a URL with `kourou_api_login`, `DEVICES_DATABASE_URL` to one with `kourou_devices_login`, and `ADMIN_DATABASE_URL` to one with `kourou_admin_login`.

Some things to know about these users:

- Each process switches to its `NOLOGIN` role (`kourou_api`, `kourou_devices` or `kourou_admin`) when it connects, so its login role must be a member of it.
- Kourou recommends the four users but does not check them: a login able to act as the owner or as another process, through `SET ROLE`, gets those rights too.
- `kourou_api`, `kourou_devices` and `kourou_admin` are cluster-wide names, so run one install per Postgres cluster, or revoke `CONNECT` on each install's database from `PUBLIC` and grant it to that install's login roles only.

## Upgrades

Both schemas share one migration history, applied only by `admin migrate`: the API and the devices process have no `migrate` command. A process refuses to start while the history is incomplete or newer than its binary, and tells you to run `admin migrate up`, see [database](../architecture/database.md#migrations). So the three processes upgrade together, with downtime, never one at a time: a replica of the previous version that restarts after the migration refuses to start.

1. Stop every Kourou process.
2. Run `admin migrate up` as the database owner (`MIGRATE_DATABASE_URL`).
3. Start the new binaries of all three processes.

## Link keys

Links are signed with an ML-DSA-44 key pair, the private key for the API and the public key for the devices process, see [signed links](../architecture/security.md#signed-links). On a trusted machine, run `kouadm certs link-keys <dir>`, which writes `link-signing.key` (mode 0600) and `link-signing.pub`, and refuses to overwrite either.

- Point `API_LINK_SIGNING_KEY` at the private key and `DEVICES_LINK_PUBLIC_KEY` at the public one, and hand the devices process nothing else of the pair.
- Keys from elsewhere must be PKCS#8 PEM for the private key and PKIX PEM for the public one, and the API and the devices process refuse any other type.
- The devices process refuses to start without its public key.
- Rotating the pair voids every open link, and a withdrawn service account's links stop working by themselves.
- Give the devices process read-only storage credentials (S3 `GetObject`, or read access to the directory), since it never writes a file.
- The devices process never creates the bucket or the directory: start the API first, which creates them, and expect wrong devices credentials to show on the first download as a logged server error.

## Admin certificates

The admin API accepts only post-quantum mutual TLS: TLS 1.3, an ML-KEM key exchange and ML-DSA certificates on both sides, with no classical fallback, see [ADR 0004](../adr/0004-admin-process-post-quantum-mtls.md). curl and other OpenSSL clients never present an ML-DSA certificate, so they cannot reach the admin port; operators use `kouadm`, which also issues the certificates.

On a machine you trust, keeping the CA key there:

1. Issue the CA: `kouadm certs ca <dir>`.
2. Issue the admin server certificate: `kouadm certs server <dir> <host>...`, with DNS names or IP addresses, then point `ADMIN_TLS_CERT`, `ADMIN_TLS_KEY` and `ADMIN_CLIENT_CA` at `<dir>/admin-server.pem`, `<dir>/admin-server.key` and `<dir>/ca.pem`.
3. Issue an operator's profile: `kouadm certs profile <dir> <name> <url>`, which writes it into `KOUADM_HOME`, see [clients](../reference/clients.md#the-kouadm-cli).

What to know about these certificates:

- The CA key must sit on the machine issuing profiles.
- Every certificate is valid 3650 days, with a seed-only ML-DSA-65 key in a file of mode 0600.
- `certs` never overwrites an existing file or profile.
- An ML-DSA key from elsewhere must be PKCS#8 seed-only, generated with `-provparam ml-dsa.output_formats=seed-only`.
- The admin process refuses to start without an ML-DSA key on every certificate, or with an empty client bundle or a missing file.
- It reads certificates at startup only and has no CRL, so revoke a certificate by removing it from the `ADMIN_CLIENT_CA` bundle, or by rotating the CA, then restart the admin process.
- Renewal is not built yet.
