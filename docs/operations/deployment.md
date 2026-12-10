# Deployment

This page describes what a real Kourou install needs and how to run it: the services it depends on, the network around it, the database users, upgrades and the admin certificates. Contributors maintain it as the contract an operator relies on, so a change to what an install needs lands here in the same change. Every environment variable is listed in [configuration.md](../reference/configuration.md), and what each component does is in the [architecture overview](../architecture/overview.md).

## Requirements

An install needs one Postgres database (version 18 or later, for `uuidv7()`), one S3 bucket or one directory, a link key pair and the admin TLS certificates, and nothing else. Keeping the list that short is deliberate: a customer self-hosts Kourou in their own cloud, and every extra service is one more thing they must run and secure.

- Production installs are meant to run on Kubernetes through a Helm chart, or on Docker Compose for small installs, but neither is built yet, see the [roadmap](../product/overview.md#roadmap).
- The `fs` storage driver suits small single-host installs; the `API_STORAGE_DIR` directory must belong to the API's user, since the driver writes files readable by their owner only, see [storage](../architecture/overview.md#storage), and the devices process must be able to read it.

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

| User                   | Used by                                | Can                                                                                               |
| ---------------------- | -------------------------------------- | ------------------------------------------------------------------------------------------------- |
| the database owner     | `admin migrate` and `api migrate` only | create and change the schemas                                                                     |
| `kourou_admin_login`   | the admin process                      | read and write the `admin` tables, run `api.used_storage` and `api.downloaded_bytes`              |
| `kourou_api_login`     | the API                                | read and write the `api` tables, run `admin.authenticate` and `admin.service_account_active`      |
| `kourou_devices_login` | the devices process                    | read no table, run only the functions it calls, see [database](../architecture/database.md#roles) |

To set them up:

1. Apply each service's migrations as the database owner, by setting `MIGRATE_DATABASE_URL` to the owner's URL and running `admin migrate up` and `api migrate up`, in any order. The owner needs `CREATEROLE` unless the `kourou_api`, `kourou_admin` and `kourou_devices` roles already exist, since the migrations create them.
2. As the role that created them, a superuser, or a role granted them `WITH ADMIN OPTION`, create one login role per process:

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

Each binary migrates only its own schema, so the API and the admin process upgrade independently of each other, and a running previous version keeps working once both migrations are applied. The devices process has no schema and no `migrate` command.

1. Run `admin migrate up` and `api migrate up` as the database owner (`MIGRATE_DATABASE_URL`), in any order.
2. Start the new binaries afterwards.

Each process refuses to start while one of its own migrations is pending, or while the other schema lacks a function it calls, and names the `migrate up` to run, see [database](../architecture/database.md#the-contracts-between-the-services).

### Release notes

- The devices release moves downloads to a third process, so before starting the new binaries run both `migrate up` commands, then create `kourou_devices_login` and generate the link key pair, see [Database users](#database-users) and [Link keys](#link-keys).
- Services API routes move under `/v1` and the services API no longer serves a file download, so update the proxy, every client's base URL and every script that downloaded with a key: they mint a link instead.
- The admin port moves from 3101 to 3102 in development, and the devices process takes 3101.
- `API_LINK_KEY` is replaced by `API_LINK_SIGNING_KEY`, and `API_DEVICES_URL` is required, so every link minted before the upgrade stops working.
- The API now also needs `admin.service_account_active`, so run `admin migrate up` before starting it.
- In development, delete `.certs/` and rerun `make admin-certs`, create `kourou_devices_login` by hand on an existing Postgres volume or recreate the volume, and rebuild the dev container.

- The monthly download limit release adds a limit to the `admin` schema and a usage table to the `api` schema, so run both `admin migrate up` and `api migrate up` before starting either new binary: the API refuses to start until `admin.download_limit` exists, and the admin process until `api.downloaded_bytes` exists.
- Every organisation starts with an unlimited download limit, so no download changes until an operator sets one.
- API replicas save their download totals every few seconds and at shutdown, so stop them gracefully to lose nothing.
- On shutdown the API waits up to 10 seconds for downloads to finish, then closes the connections still open and saves their bytes.

- The notifications release adds a subscriptions table to the `api` schema, which `api migrate up` applies, and needs no other step.
- Notifications refuse non-public destinations by default, shared address space (`100.64.0.0/10`) included, so list the ranges of any receiver inside your network in `API_WEBHOOK_ALLOWED_CIDRS`, see [webhooks](../architecture/security.md#webhooks) for the full list.
- An invalid `API_WEBHOOK_ALLOWED_CIDRS` entry stops the API from starting, naming the variable.
- A subscription's secret is stored as is, so protect database access and backups as the [security model](../architecture/security.md#webhooks) describes.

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
