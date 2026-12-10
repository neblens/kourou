# Deployment

How to run a real install, see [ARCHITECTURE.md](ARCHITECTURE.md) for what each component does.

## Requirements

An install needs one Postgres database (version 18 or later, for `uuidv7()`), one S3 bucket or one directory, a link key and the admin TLS certificates, nothing else.

- Production: Kubernetes through a Helm chart, and Docker Compose for small installs, neither built yet.
- The `fs` storage driver suits small single-host installs: the `STORAGE_DIR` directory belongs to the API's user, since its files are readable by their owner only.

## Network

- Only the API is public; Postgres and the storage stay on a private network.
- The admin port's exposure is the operator's choice, and it should stay on a private network.
- The admin process has no `/healthz`, so probes use TCP.

## Configuration

| Variable               | What it sets                                 |
| ---------------------- | -------------------------------------------- |
| `LOG_LEVEL`            | The lowest level logged, `debug`, `info`, `warn` or `error`, `info` by default, read by the API and the admin process |
| `OTEL_LOGS_EXPORTER`   | Where logs go, a comma-separated list of `console`, `otlp` and `none`, `console` (JSON on standard output) by default, read by the API and the admin process |
| `OTEL_TRACES_EXPORTER` | Where traces go, the same values, `none` by default, read by the API and the admin process |
| `OTEL_EXPORTER_OTLP_PROTOCOL` | The OTLP protocol, empty or `http/protobuf` only, `grpc` fails at startup, also checked in `OTEL_EXPORTER_OTLP_LOGS_PROTOCOL` and `OTEL_EXPORTER_OTLP_TRACES_PROTOCOL`, read by the API and the admin process |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | The collector's OTLP endpoint, read by the API and the admin process |
| `OTEL_EXPORTER_OTLP_HEADERS` | The headers sent to the collector, often its credentials, so a secret, read by the API and the admin process |
| `OTEL_SERVICE_NAME`    | The service name in telemetry, `kourou-api` or `kourou-admin` by default |
| `OTEL_RESOURCE_ATTRIBUTES` | The extra resource attributes in telemetry, comma-separated `key=value`, read by the API and the admin process |
| `OTEL_TRACES_SAMPLER`  | The trace sampler, read by the API and the admin process |
| `DATABASE_URL`         | The Postgres database, ideally with one of three users: the owner for `migrate`, a member of `kourou_admin` for the admin process, and a member of `kourou_api` for the API |
| `STORAGE_DRIVER`       | The storage driver, `s3` by default or `fs`  |
| `STORAGE_DIR`          | The directory holding every file, required with `fs` |
| `S3_ENDPOINT`          | The S3-compatible endpoint, empty for AWS S3, only with `s3` |
| `S3_REGION`            | The bucket region, `us-east-1` by default, only with `s3` |
| `S3_BUCKET`            | The bucket holding every file, only with `s3` |
| `S3_ACCESS_KEY_ID`     | The storage access key, only with `s3`       |
| `S3_SECRET_ACCESS_KEY` | The storage secret key, only with `s3`       |
| `LINK_KEY`             | The API's key for signing links, at least 32 characters, so rotating it voids open links |
| `PORT`                 | The API port, `3100` by default              |
| `MAX_FILE_SIZE`        | The default cap in bytes on each build file, `2147483648` by default, read by the API only |
| `TRUSTED_PROXIES`      | The proxies in front of the API, comma-separated IPs or CIDRs, empty by default, read by the API only |
| `WEBHOOK_ALLOWED_CIDRS` | The private ranges the API may send notifications to, comma-separated IPs or CIDRs, empty by default, read by the API only |
| `RATE_LIMIT_IP`        | The API's requests per client IP, `1200/m` by default, read by the API only |
| `RATE_LIMIT_READ`      | The API's read requests per service account, `600/m` by default, read by the API only |
| `RATE_LIMIT_WRITE`     | The API's write requests per service account, `120/m` by default, read by the API only |
| `RATE_LIMIT_TRANSFER`  | The API's upload starts and keyed downloads per service account, `60/m` by default, read by the API only |
| `RATE_LIMIT_LINK`      | The API's download link requests per service account, `300/m` by default, read by the API only |
| `ADMIN_PORT`           | The admin process's port, `3101` by default  |
| `ADMIN_RATE_LIMIT_READ` | The admin API's read requests per client certificate, `300/m` by default, read by the admin process only |
| `ADMIN_RATE_LIMIT_WRITE` | The admin API's write requests per client certificate, `60/m` by default, read by the admin process only |
| `ADMIN_TLS_CERT`       | The admin process's server certificate, with an ML-DSA key |
| `ADMIN_TLS_KEY`        | The admin process's server key, PKCS#8 seed-only |
| `ADMIN_CLIENT_CA`      | The admin process's PEM bundle of trusted client CAs or certificates, each with an ML-DSA key |
| `KOUADM_HOME`          | The `kouadm` CLI's folder of profile folders, `kouadm` in the user config directory by default, read by the CLI only |
| `KOUROU_HOME`          | The `kourou` CLI's folder of profile folders, `kourou` in the user config directory by default, read by the CLI only |

## Rate limits

- A rate is `<count>/[<n>]<s|m|h>`, such as `600/m` or `600/5m`, or `off` to disable it, and an invalid value stops the process from starting, naming the variable.
- A rate `N/P` allows a burst of N requests, then one more every P/N, so `600/5m` allows the same pace as `120/m` with a larger burst.
- Limits live in memory per instance, so N instances allow up to N times the budget.
- Behind a proxy, list it in `TRUSTED_PROXIES`, or every client shares the proxy's address and its budget.
- From a listed proxy the API takes the client IP as the rightmost `X-Forwarded-For` hop not in the list, and ignores the header from any other peer.
- A hop the API cannot read falls back to the proxy's address.
- Clients of one IPv6 /64 share a budget.

## Database users

Give a real install three database users, each handed only to what needs it:

| User                 | Used by                                  | Can                                        |
| -------------------- | ---------------------------------------- | ------------------------------------------ |
| the database owner   | `admin migrate` and `api migrate` only   | create and change the schemas               |
| `kourou_admin_login` | the admin process                        | read and write the `admin` tables, run `api.used_storage` |
| `kourou_api_login`   | the API                                  | read and write the `api` tables, run `admin.authenticate` |

1. Apply each service's migrations as the database owner, which needs `CREATEROLE` unless the `kourou_api` and `kourou_admin` roles already exist: `admin migrate up` and `api migrate up`, in any order.
2. As the role that created `kourou_api` and `kourou_admin`, a superuser, or a role granted them `WITH ADMIN OPTION`, create one login role per process:

   ```sql
   CREATE ROLE kourou_api_login LOGIN PASSWORD '...' IN ROLE kourou_api;
   CREATE ROLE kourou_admin_login LOGIN PASSWORD '...' IN ROLE kourou_admin;
   ```

3. Give the API a `DATABASE_URL` with `kourou_api_login`, and the admin process one with `kourou_admin_login`.

- Each process switches to its `NOLOGIN` role when it connects, so its login role must be a member of it.
- Kourou does not check the users: a login able to act as the owner or as the other process, through `SET ROLE`, gets those rights too.
- `kourou_api` and `kourou_admin` are cluster-wide names: run one install per Postgres cluster, or revoke `CONNECT` on each install's database from `PUBLIC` and grant it to that install's login roles only.

## Upgrades

- Each binary migrates only its own schema.
- Run `admin migrate up` and `api migrate up` as the database owner, in any order, before starting either new version.
- Each process refuses to start while one of its own migrations is pending, or while the other schema lacks a function it calls, naming the `migrate up` to run.
- A running previous version keeps working once both migrations are applied, so start the new binaries afterwards.
- The notifications release adds a subscriptions table to the `api` schema, which `api migrate up` applies, and needs no other step.
- Notifications refuse non-public destinations by default, shared address space (`100.64.0.0/10`) and NAT64 addresses embedding a private one included, so list in `WEBHOOK_ALLOWED_CIDRS` the ranges of any receiver inside your network.
- An invalid `WEBHOOK_ALLOWED_CIDRS` entry stops the API from starting, naming the variable.
- A subscription's secret is stored as is, since signing needs it, so protect database access and backups as you do the link key.

## Admin certificates

On a machine you trust, keeping the CA key there:

1. Issue the CA: `kouadm certs ca <dir>`.
2. Issue the admin server certificate: `kouadm certs server <dir> <host>...` (DNS names or IP addresses), then point `ADMIN_TLS_CERT`, `ADMIN_TLS_KEY` and `ADMIN_CLIENT_CA` at `<dir>/admin-server.pem`, `<dir>/admin-server.key` and `<dir>/ca.pem`.
3. Issue an operator's profile: `kouadm certs profile <dir> <name> <url>`, which writes it into `KOUADM_HOME`.

- The CA key must sit on the machine issuing profiles.
- Every certificate is valid 3650 days, with a seed-only ML-DSA-65 key in a file of mode 0600.
- `certs` never overwrites an existing file or profile.
- An ML-DSA key from elsewhere must be PKCS#8 seed-only, generated with `-provparam ml-dsa.output_formats=seed-only`.
- Revoke a certificate by removing it from the bundle, or rotating the CA, then restart the admin process, which reads certificates at startup only.
- Renewal is not built yet.
