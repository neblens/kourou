---
title: Configuration
description: The environment variables each Kourou process reads, which are secrets, and how rate limits are written.
sidebar:
  order: 8
---

Each process reads its settings from environment variables at startup, and refuses to start on an invalid value.

Each variable is prefixed with its process (`API_`, `DEVICES_`, `ADMIN_`, or `MIGRATE_` for the admin image's `migrate` and `master-key` commands), so all processes can share one environment.
The [install diagnostic](/operate/reference/client/install/write-a-diagnostic/#instances) lists each instance's set variables and shows the value of only the options it declares as non-secret, so a variable not marked secret here can still read `masked` there.
A variable marked secret belongs in your secret store, never in a file checked into a repository.

## Services API

| Variable                                | Secret | Meaning                                                                                                                                  | Default                   |
| --------------------------------------- | ------ | ---------------------------------------------------------------------------------------------------------------------------------------- | ------------------------- |
| `API_DATABASE_URL`                      | yes    | Postgres URL of the `kourou_api_login` user                                                                                              | required                  |
| `API_PORT`                              |        | Port it listens on                                                                                                                       | `3100`                    |
| `API_LINK_SIGNING_KEY`                  | yes    | Path to the private key that signs every upload and download link                                                                        | required                  |
| `API_DEVICES_URL`                       |        | Public root of the devices API that minted links point at, `https`, or `http` to localhost                                               | required                  |
| `API_STORAGE_DRIVER`                    |        | `s3` or `fs`                                                                                                                             | `s3`                      |
| `API_S3_ENDPOINT`                       |        | S3-compatible endpoint                                                                                                                   |                           |
| `API_S3_REGION`                         |        | Bucket region                                                                                                                            | `us-east-1`               |
| `API_S3_BUCKET`                         |        | Bucket name, which must exist: the API checks it at startup                                                                              |                           |
| `API_S3_ACCESS_KEY_ID`                  | yes    | Storage credentials with write access                                                                                                    |                           |
| `API_S3_SECRET_ACCESS_KEY`              | yes    | Storage credentials with write access                                                                                                    |                           |
| `API_STORAGE_DIR`                       |        | Directory for the `fs` driver, owned by the API's user                                                                                   |                           |
| `API_DEFAULT_MAX_FILE_SIZE`             |        | Install-wide build file size cap in bytes, from 1048576 (1 MiB) to 9999 × 4 GiB                                                          | 2147483648 (2 GiB)        |
| `API_DEFAULT_MAX_PENDING_NOTIFICATIONS` |        | Install-wide cap of pending notifications per subscription, a whole number of at least 100, for each organization with no cap of its own | `100` when unset or empty |
| `API_TRUSTED_PROXIES`                   |        | Comma-separated IP addresses or CIDRs of your proxies, see [run behind a proxy](/operate/guides/install/run-behind-a-proxy/)             | none                      |
| `API_UPLOAD_ORIGINS`                    |        | Comma-separated origins of the web pages allowed to send upload chunks from a browser, see below                                         | none                      |
| `API_WEBHOOK_ALLOWED_CIDRS`             |        | Comma-separated non-public ranges `https` webhooks may reach                                                                             | none                      |
| `API_WEBHOOK_HTTP_CIDRS`                |        | Comma-separated private or loopback ranges webhooks may reach over plain `http` as well as `https`, see below                            | none                      |
| `API_RATE_LIMIT_IP`                     |        | Budget per client IP address                                                                                                             | `1200/m`                  |
| `API_RATE_LIMIT_READ`                   |        | Budget per service account for reads                                                                                                     | `600/m`                   |
| `API_RATE_LIMIT_WRITE`                  |        | Budget per service account for writes                                                                                                    | `120/m`                   |
| `API_RATE_LIMIT_TRANSFER`               |        | Budget per service account for starting uploads                                                                                          | `60/m`                    |
| `API_RATE_LIMIT_LINK`                   |        | Budget per service account for minting download links                                                                                    | `300/m`                   |
| `API_RATE_LIMIT_CHUNK`                  |        | Budget per service account for sending chunks, counted once the upload link verifies                                                     | `240/m`                   |
| `API_MASTER_KEY_DRIVER`                 |        | `transit` for an OpenBao or Vault Transit engine, which turns on build encryption, see below                                             | unset: no encryption      |
| `API_MASTER_KEY_URL`                    |        | Transit mount of your key service, such as `http://openbao:8200/v1/<namespace>/transit`, required with `API_MASTER_KEY_DRIVER`           |                           |
| `API_MASTER_KEY_NAME`                   |        | Name of the Transit key, required with `API_MASTER_KEY_DRIVER`                                                                           |                           |
| `API_MASTER_KEY_TOKEN`                  | yes    | [Token of the services API](/operate/guides/custom-deployment/encrypt-builds-at-rest/#get-the-tokens), required with the driver          |                           |
| `API_LOG_LEVEL`                         |        | `debug`, `info`, `warn` or `error`                                                                                                       | `info`                    |

`API_MASTER_KEY_DRIVER` and `DEVICES_MASTER_KEY_DRIVER` turn on [build and subscription secret encryption](/operate/guides/custom-deployment/encrypt-builds-at-rest/), and each process refuses to start, with an error starting `master key:`, when the driver is unknown, or its key service does not answer or does not hold the key, and the services API also when its driver is unset while an encrypted build, subscription secret or storage location key pair is stored.

`API_DEFAULT_MAX_PENDING_NOTIFICATIONS` below 100 or not a whole number stops the API at startup with an error naming the variable.

A value of `API_DEFAULT_MAX_FILE_SIZE` above 9999 × 4 GiB stops the API at startup.

`API_MAX_FILE_SIZE`, the name `API_DEFAULT_MAX_FILE_SIZE` had before, stops the API at startup with an error asking you to rename it.

`API_WEBHOOK_HTTP_CIDRS` takes only ranges inside `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `127.0.0.0/8`, `fc00::/7` or `::1/128`, and the API refuses to start, naming the variable, on any other, link-local addresses such as the cloud metadata endpoint included.

`API_UPLOAD_ORIGINS` lets a web page upload a build from a visitor's browser:

- Each origin is a bare, lowercase `https://host[:port]`, or `http://` to `localhost`, `127.0.0.1` or `[::1]`, with no default port, path, trailing slash, query, user info or `*`, as a browser sends it, and the API refuses to start, naming the variable, on any other value.
- Spaces and empty entries are ignored.
- Unset, the API answers no CORS header, as before.
- For a listed origin only, every answer to `PUT /v1/models/*/versions/*/builds/*/file`, refusals included, carries `Access-Control-Allow-Origin` set to that origin, `Access-Control-Expose-Headers: Range, Retry-After` and `Vary: Origin`.
- The browser's preflight, `OPTIONS` on the same path, answers `204` with `Access-Control-Allow-Methods: PUT`, `Access-Control-Allow-Headers: Content-Range, Content-Type` and `Access-Control-Max-Age: 600` for a listed origin, and `404` otherwise.
- Kourou never answers `*` nor allows credentials, see [browser uploads](/operate/security/browser-uploads/).
- The visitors' browsers must reach the services API's chunk route, so it cannot stay on a private network only.
- A `429` from `API_RATE_LIMIT_IP` carries no CORS headers, so a browser sees a network error and the browser SDK retries it.

You can set a different file size cap per organization, see [Set an organization's limits](/operate/guides/limits/set-organization-limits/), and a request budget shared by an organization's service accounts, see [Set an organization's rate limits](/operate/guides/limits/set-organization-rate-limits/).

## Devices API

| Variable                       | Secret | Meaning                                                                                              | Default              |
| ------------------------------ | ------ | ---------------------------------------------------------------------------------------------------- | -------------------- |
| `DEVICES_DATABASE_URL`         | yes    | Postgres URL of the `kourou_devices_login` user                                                      | required             |
| `DEVICES_PORT`                 |        | Port it listens on                                                                                   | `3101`               |
| `DEVICES_LINK_PUBLIC_KEY`      |        | Path to the public key that checks links, which cannot mint one                                      | required             |
| `DEVICES_STORAGE_DRIVER`       |        | `s3` or `fs`, the same as the API's                                                                  | `s3`                 |
| `DEVICES_S3_ENDPOINT`          |        | S3-compatible endpoint                                                                               |                      |
| `DEVICES_S3_REGION`            |        | Bucket region                                                                                        | `us-east-1`          |
| `DEVICES_S3_BUCKET`            |        | Bucket name, the same as the API's                                                                   |                      |
| `DEVICES_S3_ACCESS_KEY_ID`     | yes    | Read-only storage credentials                                                                        |                      |
| `DEVICES_S3_SECRET_ACCESS_KEY` | yes    | Read-only storage credentials                                                                        |                      |
| `DEVICES_STORAGE_DIR`          |        | Same directory as `API_STORAGE_DIR`, run as the API's user                                           |                      |
| `DEVICES_TRUSTED_PROXIES`      |        | Comma-separated IP addresses or CIDRs of your proxies                                                | none                 |
| `DEVICES_RATE_LIMIT_IP`        |        | Budget per client IP address                                                                         | `1200/m`             |
| `DEVICES_MASTER_KEY_DRIVER`    |        | `transit`, the same as the API's                                                                     | unset: no encryption |
| `DEVICES_MASTER_KEY_URL`       |        | Transit mount of your key service, the same as the API's                                             |                      |
| `DEVICES_MASTER_KEY_NAME`      |        | Name of the Transit key, the same as the API's                                                       |                      |
| `DEVICES_MASTER_KEY_TOKEN`     | yes    | [Token of the devices API](/operate/guides/custom-deployment/encrypt-builds-at-rest/#get-the-tokens) |                      |
| `DEVICES_LOG_LEVEL`            |        | `debug`, `info`, `warn` or `error`                                                                   | `info`               |

- Create the bucket or the directory yourself, since neither process creates it: the API checks it at startup, so start the API first.
- Give it read-only credentials, such as S3 `GetObject` only, since it never writes a file.

## Admin process

| Variable                     | Secret | Meaning                                                                                                                                     | Default                 |
| ---------------------------- | ------ | ------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------- |
| `ADMIN_DATABASE_URL`         | yes    | Postgres URL of the `kourou_admin_login` user                                                                                               | required                |
| `ADMIN_PORT`                 |        | Port it listens on                                                                                                                          | `3102`                  |
| `ADMIN_TLS_CERT`             |        | Path to the admin server certificate                                                                                                        | required                |
| `ADMIN_TLS_KEY`              | yes    | Path to the admin server's private key                                                                                                      | required                |
| `ADMIN_CLIENT_CA`            |        | Path to the bundle of CAs whose operator certificates are accepted                                                                          | required                |
| `ADMIN_RATE_LIMIT_READ`      |        | Budget per operator certificate for reads                                                                                                   | `300/m`                 |
| `ADMIN_RATE_LIMIT_WRITE`     |        | Budget per operator certificate for writes                                                                                                  | `60/m`                  |
| `ADMIN_LOG_LEVEL`            |        | `debug`, `info`, `warn` or `error`                                                                                                          | `info`                  |
| `ADMIN_STORAGE_DRIVER`       |        | `s3` or `fs`, the same as the API's, to check the storage in the install diagnostic                                                         | unset: no storage check |
| `ADMIN_S3_ENDPOINT`          |        | S3-compatible endpoint                                                                                                                      |                         |
| `ADMIN_S3_REGION`            |        | Bucket region                                                                                                                               |                         |
| `ADMIN_S3_BUCKET`            |        | Bucket name, the same as the API's                                                                                                          |                         |
| `ADMIN_S3_ACCESS_KEY_ID`     | yes    | Storage credentials with `s3:ListBucket` on the bucket only                                                                                 |                         |
| `ADMIN_S3_SECRET_ACCESS_KEY` | yes    | Storage credentials with `s3:ListBucket` on the bucket only                                                                                 |                         |
| `ADMIN_STORAGE_DIR`          |        | Same directory as `API_STORAGE_DIR`, mounted read-only                                                                                      |                         |
| `ADMIN_MASTER_KEY_DRIVER`    |        | `transit`, the same as the API's, to encrypt storage location key pairs                                                                     | unset: no encryption    |
| `ADMIN_MASTER_KEY_URL`       |        | Transit mount of your key service, the same as the API's                                                                                    |                         |
| `ADMIN_MASTER_KEY_NAME`      |        | Name of the Transit key, the same as the API's                                                                                              |                         |
| `ADMIN_MASTER_KEY_TOKEN`     | yes    | [Token of the admin process](/operate/guides/custom-deployment/encrypt-builds-at-rest/#get-the-tokens), which can encrypt and never decrypt |                         |

- When the APIs have a master key, set these four variables too: without them, the admin process refuses to [declare a storage location](/operate/reference/client/locations/create-a-storage-location/) or replace its key pairs.
- Without them, it also refuses to declare a location while a declared one has an encrypted key pair.
- The admin process refuses to start on an unknown driver, on a URL, name or token without a driver, on a driver without all three, and while a key service grant step is pending.
- It does not contact the key service at startup, so it starts while the key service is locked or unreachable.

The `ADMIN_STORAGE_*` and `ADMIN_S3_*` variables are optional: the admin process reads them only when the install diagnostic runs, never at startup, and with `ADMIN_STORAGE_DRIVER` unset the diagnostic reports the storage as failing with `set ADMIN_STORAGE_DRIVER to check the storage`.

A certificate signed by one of these CAs is necessary, not sufficient: its operator must also be registered and not revoked.

## Migrations

| Variable                            | Secret | Meaning                                                                                                                                                                                                                                                                                               |
| ----------------------------------- | ------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `MIGRATE_DATABASE_URL`              | yes    | Postgres URL of the database owner, used only by the admin image's `migrate` command                                                                                                                                                                                                                  |
| `MIGRATE_API_PASSWORD`              | yes    | Password `migrate up` sets on `kourou_api_login`, creating the login if missing; unset leaves it untouched                                                                                                                                                                                            |
| `MIGRATE_DEVICES_PASSWORD`          | yes    | Password `migrate up` sets on `kourou_devices_login`, the same way                                                                                                                                                                                                                                    |
| `MIGRATE_ADMIN_PASSWORD`            | yes    | Password `migrate up` sets on `kourou_admin_login`, the same way                                                                                                                                                                                                                                      |
| `MIGRATE_MASTER_KEY_DRIVER`         |        | `transit`, required by `master-key rewrap`, which stops with an error naming it when unset                                                                                                                                                                                                            |
| `MIGRATE_MASTER_KEY_URL`            |        | Transit mount of your key service, the same as `API_MASTER_KEY_URL`                                                                                                                                                                                                                                   |
| `MIGRATE_MASTER_KEY_NAME`           |        | Name of the Transit key, the same as `API_MASTER_KEY_NAME`                                                                                                                                                                                                                                            |
| `MIGRATE_MASTER_KEY_TOKEN`          | yes    | [Token](/operate/guides/custom-deployment/encrypt-builds-at-rest/#get-the-tokens) of `migrate up`, which writes the key service policies and encrypts stored subscription secrets and storage location key pairs, needed only when one is pending, or token of `master-key rewrap`, given for one run |
| `MIGRATE_MASTER_KEY_NAMESPACE`      |        | Key service namespace `migrate up` writes the policies in, the one your tokens are issued in, such as `team/kourou`: the namespace of the Transit mount or one above it; unset means the root namespace                                                                                               |
| `MIGRATE_MASTER_KEY_GRANTS_APPLIED` |        | `true` makes `migrate up` record each pending key service grant step without calling your key service, for policies you [apply by hand](/operate/guides/custom-deployment/encrypt-builds-at-rest/#apply-the-policies-by-hand); unset or `false` writes them with the token                            |

See [set up the database](/operate/guides/custom-deployment/set-up-the-database/) for the four database users and how to create them.

## Telemetry

Every process reads the standard OpenTelemetry variables, unprefixed and shared.

| Variable                      | Secret | Meaning                                                                  | Default         |
| ----------------------------- | ------ | ------------------------------------------------------------------------ | --------------- |
| `OTEL_LOGS_EXPORTER`          |        | `console`, `otlp` or `none`, comma-separated                             | `console`       |
| `OTEL_TRACES_EXPORTER`        |        | `console`, `otlp` or `none`, comma-separated                             | `none`          |
| `OTEL_EXPORTER_OTLP_HEADERS`  | often  | Headers sent to your collector, often its credentials                    |                 |
| `OTEL_EXPORTER_OTLP_PROTOCOL` |        | `http/protobuf` only: any other value, such as `grpc`, stops the process | `http/protobuf` |

- Each process always reports as `kourou-api`, `kourou-devices` or `kourou-admin`, and ignores a service name set through `OTEL_SERVICE_NAME` or `OTEL_RESOURCE_ATTRIBUTES`.
- `OTEL_EXPORTER_OTLP_LOGS_PROTOCOL` and `OTEL_EXPORTER_OTLP_TRACES_PROTOCOL` accept `http/protobuf` only too.
- The other `OTEL_*` variables, such as the collector's endpoint, follow the OpenTelemetry specification.

## Docker Compose

The Compose file of [Deploy Kourou in production](/operate/guides/install/deploy-kourou-in-production/) reads these variables from the `.env` file next to it, and sets the others for its own Postgres and storage folder.
`kouadm compose init` writes the required ones, with a random 64-character hex password each.

| Variable                            | Secret | Meaning                                                                                                                                      | Default         |
| ----------------------------------- | ------ | -------------------------------------------------------------------------------------------------------------------------------------------- | --------------- |
| `KOUROU_VERSION`                    |        | Release tag of every Kourou image, such as `v1.2.0`                                                                                          | required        |
| `COMPOSE_PROFILES`                  |        | Comma-separated Compose profiles to turn on: `openbao` adds the OpenBao service `bao`, its data in the `kourou_bao` volume                   | none            |
| `POSTGRES_PASSWORD`                 | yes    | Password of the database owner                                                                                                               | required        |
| `API_DB_PASSWORD`                   | yes    | Password of `kourou_api_login`                                                                                                               | required        |
| `DEVICES_DB_PASSWORD`               | yes    | Password of `kourou_devices_login`                                                                                                           | required        |
| `ADMIN_DB_PASSWORD`                 | yes    | Password of `kourou_admin_login`                                                                                                             | required        |
| `DEVICES_URL`                       |        | Becomes `API_DEVICES_URL`, the public devices root that minted links point at                                                                | required        |
| `API_ADDRESS`                       |        | Host address the services API's port 3100 is published on                                                                                    | `127.0.0.1`     |
| `ADMIN_ADDRESS`                     |        | Host address the admin process's port 3102 is published on                                                                                   | `127.0.0.1`     |
| `TRUSTED_PROXIES`                   |        | Becomes `API_TRUSTED_PROXIES` and `DEVICES_TRUSTED_PROXIES`                                                                                  | none            |
| `DEVICES_ADDRESS`                   |        | Host address the devices API's port 3101 is published on                                                                                     | every address   |
| `KOUROU_SUBNET`                     |        | Subnet of the Docker network `kourou`                                                                                                        | `10.213.0.0/24` |
| `API_UPLOAD_ORIGINS`                |        | Passed to the services API, see above                                                                                                        | none            |
| `API_WEBHOOK_ALLOWED_CIDRS`         |        | Passed to the services API, see above                                                                                                        | none            |
| `API_WEBHOOK_HTTP_CIDRS`            |        | Passed to the services API, see above                                                                                                        | none            |
| `DEFAULT_MAX_PENDING_NOTIFICATIONS` |        | Becomes `API_DEFAULT_MAX_PENDING_NOTIFICATIONS`                                                                                              | `100`           |
| `API_RATE_LIMIT_IP`                 |        | Passed to the services API, see above                                                                                                        | `1200/m`        |
| `API_RATE_LIMIT_CHUNK`              |        | Passed to the services API, see above                                                                                                        | `240/m`         |
| `API_MASTER_KEY_DRIVER`             |        | Passed to the services API and the `migrate` service, see above                                                                              | none            |
| `API_MASTER_KEY_URL`                |        | Passed to the services API and the `migrate` service, see above                                                                              | none            |
| `API_MASTER_KEY_NAME`               |        | Passed to the services API and the `migrate` service, see above                                                                              | none            |
| `API_MASTER_KEY_TOKEN`              | yes    | Passed to the services API, see [get the tokens](/operate/guides/custom-deployment/encrypt-builds-at-rest/#get-the-tokens)                   | none            |
| `DEVICES_MASTER_KEY_DRIVER`         |        | Passed to the devices API, see above                                                                                                         | none            |
| `DEVICES_MASTER_KEY_URL`            |        | Passed to the devices API, see above                                                                                                         | none            |
| `DEVICES_MASTER_KEY_NAME`           |        | Passed to the devices API, see above                                                                                                         | none            |
| `DEVICES_MASTER_KEY_TOKEN`          | yes    | Passed to the devices API, see [get the tokens](/operate/guides/custom-deployment/encrypt-builds-at-rest/#get-the-tokens)                    | none            |
| `ADMIN_MASTER_KEY_DRIVER`           |        | Passed to the admin process, see above                                                                                                       | none            |
| `ADMIN_MASTER_KEY_URL`              |        | Passed to the admin process, see above                                                                                                       | none            |
| `ADMIN_MASTER_KEY_NAME`             |        | Passed to the admin process, see above                                                                                                       | none            |
| `ADMIN_MASTER_KEY_TOKEN`            | yes    | Passed to the admin process, see [get the tokens](/operate/guides/custom-deployment/encrypt-builds-at-rest/#get-the-tokens)                  | none            |
| `BACKUP_MASTER_KEY_TOKEN`           | yes    | Read by `kouadm` alone, to [copy the OpenBao](/operate/reference/client/compose/back-up-a-compose-install/) of the `bao` service             | none            |
| `MIGRATE_MASTER_KEY_TOKEN`          | yes    | [Token](/operate/guides/custom-deployment/encrypt-builds-at-rest/#get-the-tokens) for one run of the `migrate` service, never kept in `.env` | none            |
| `MIGRATE_MASTER_KEY_NAMESPACE`      |        | Passed to the admin image, see above                                                                                                         | none            |
| `MIGRATE_MASTER_KEY_GRANTS_APPLIED` |        | Passed to the admin image, see above                                                                                                         | none            |
| `STORAGE_DRIVER`                    |        | `fs` for the `storage` folder or `s3` for a bucket, becomes `API_STORAGE_DRIVER`, `DEVICES_STORAGE_DRIVER` and `ADMIN_STORAGE_DRIVER`        | `fs`            |
| `S3_ENDPOINT`                       |        | Becomes `API_S3_ENDPOINT`, `DEVICES_S3_ENDPOINT` and `ADMIN_S3_ENDPOINT`                                                                     | none            |
| `S3_REGION`                         |        | Becomes `API_S3_REGION`, `DEVICES_S3_REGION` and `ADMIN_S3_REGION`                                                                           | `us-east-1`     |
| `S3_BUCKET`                         |        | Becomes `API_S3_BUCKET`, `DEVICES_S3_BUCKET` and `ADMIN_S3_BUCKET`                                                                           | none            |
| `API_S3_ACCESS_KEY_ID`              | yes    | Write-access storage credentials, passed to the services API only                                                                            | none            |
| `API_S3_SECRET_ACCESS_KEY`          | yes    | Write-access storage credentials, passed to the services API only                                                                            | none            |
| `DEVICES_S3_ACCESS_KEY_ID`          | yes    | Read-only storage credentials, passed to the devices API only                                                                                | none            |
| `DEVICES_S3_SECRET_ACCESS_KEY`      | yes    | Read-only storage credentials, passed to the devices API only                                                                                | none            |
| `ADMIN_S3_ACCESS_KEY_ID`            | yes    | List-only (`s3:ListBucket`) storage credentials, passed to the admin process only                                                            | none            |
| `ADMIN_S3_SECRET_ACCESS_KEY`        | yes    | List-only (`s3:ListBucket`) storage credentials, passed to the admin process only                                                            | none            |

- The `S3_*` and key variables apply only when `STORAGE_DRIVER` is `s3`, which `kouadm compose init --storage s3` writes with the others empty, to fill before `docker compose up`.
- [`kouadm compose bao configure`](/operate/reference/client/compose/set-up-openbao/) adds `openbao` to `COMPOSE_PROFILES`, writes the driver, URL and name of the master key for both APIs and the admin process, their three tokens and `BACKUP_MASTER_KEY_TOKEN`.
- The admin process mounts the `storage` folder read-only, and checks it or the bucket only when the install diagnostic runs.
- Switching an existing install to `s3` means adding these lines to `.env`, and `kouadm` does not move the build files already in `storage` into the bucket.
- The devices API's port 3101 is published on every host address, IPv4 and IPv6, unless you set `DEVICES_ADDRESS`, such as `127.0.0.1` when a proxy on the host is the only entry point.
- The services API resolves `host.docker.internal` to the Docker host's gateway address, such as `172.17.0.1` on Linux, so a webhook reaches a server on the host once you list that address alone, as `172.17.0.1/32`, in `API_WEBHOOK_HTTP_CIDRS`.
- That address opens every port on the host to webhooks, so list it on a development machine only, never on a host running other services.
- A broader Docker range, such as `172.16.0.0/12`, also lets webhooks reach Kourou's own containers, so never list one.
- The services API and the devices API also join the Docker network `kourou`, for a proxy run from another Compose file, and `KOUROU_SUBNET` lets that proxy pin an address on it.
- The passwords go into connection URLs, so a password you change keeps to letters and digits, such as the output of `openssl rand -hex 32`.
- `migrate up` refuses a login password that is not printable ASCII.
- `POSTGRES_PASSWORD` applies only when the database is first created, so keep it once set.
- Each `docker compose up` runs `migrate up`, which sets the three logins' passwords to the values in `.env`, so a changed one applies on the next.

## Helm chart

The chart of [Deploy Kourou on Kubernetes](/operate/guides/kubernetes/deploy-kourou-on-kubernetes/) is `oci://ghcr.io/neblens/charts/kourou`, for Kubernetes 1.30 or later.
Its version is the release tag without the `v`: chart `1.2.0` runs the `v1.2.0` images, and no value changes the image tag.

| Value                    | Meaning                                                                                                                        | Default              |
| ------------------------ | ------------------------------------------------------------------------------------------------------------------------------ | -------------------- |
| `devicesUrl`             | Becomes `API_DEVICES_URL`, the public devices root that minted links point at                                                  | required             |
| `s3.endpoint`            | S3-compatible endpoint of the three processes, empty for AWS                                                                   | empty                |
| `s3.region`              | Bucket region                                                                                                                  | `us-east-1`          |
| `s3.bucket`              | Existing bucket, the only storage a cluster install supports                                                                   | required             |
| `masterKey.url`          | Transit mount of your key service, turns on encryption with `masterKey.name`                                                   | empty: no encryption |
| `masterKey.name`         | Name of the Transit key, set with `masterKey.url`                                                                              | empty: no encryption |
| `migrate.existingSecret` | Secret holding `MIGRATE_DATABASE_URL` and the three `MIGRATE_*_PASSWORD`                                                       | required             |
| `migrate.env`            | Other `MIGRATE_*` variables that are not secret                                                                                | `{}`                 |
| `api.existingSecret`     | Secret holding `API_DATABASE_URL`, `API_S3_ACCESS_KEY_ID` and `API_S3_SECRET_ACCESS_KEY`                                       | required             |
| `api.linkKeySecret`      | Secret holding the file `link-signing.key`                                                                                     | required             |
| `api.env`                | Other `API_*` and `OTEL_*` variables that are not secret                                                                       | `{}`                 |
| `api.replicas`           | Services API pods                                                                                                              | `2`                  |
| `api.resources`          | Kubernetes resource requests and limits of each pod                                                                            | `{}`                 |
| `devices.existingSecret` | Secret holding `DEVICES_DATABASE_URL`, `DEVICES_S3_ACCESS_KEY_ID` and `DEVICES_S3_SECRET_ACCESS_KEY`                           | required             |
| `devices.linkKeySecret`  | Secret holding the file `link-signing.pub`                                                                                     | required             |
| `devices.env`            | Other `DEVICES_*` and `OTEL_*` variables that are not secret                                                                   | `{}`                 |
| `devices.replicas`       | Devices API pods                                                                                                               | `2`                  |
| `devices.resources`      | Kubernetes resource requests and limits of each pod                                                                            | `{}`                 |
| `admin.existingSecret`   | Secret holding `ADMIN_DATABASE_URL`, `ADMIN_S3_ACCESS_KEY_ID` and `ADMIN_S3_SECRET_ACCESS_KEY`                                 | required             |
| `admin.tlsSecret`        | Secret holding the files `admin-server.pem`, `admin-server.key` and `ca.pem`                                                   | required             |
| `admin.env`              | Other `ADMIN_*` and `OTEL_*` variables that are not secret                                                                     | `{}`                 |
| `admin.replicas`         | Admin process pods                                                                                                             | `1`                  |
| `admin.resources`        | Kubernetes resource requests and limits of each pod                                                                            | `{}`                 |
| `admin.allowedFrom`      | [NetworkPolicy peers](https://kubernetes.io/docs/concepts/services-networking/network-policies/) that may reach the admin port | `[]`: none           |

- Each Secret named by an `existingSecret` value holds its process's secret variables under the names on this page, such as `API_MASTER_KEY_TOKEN` with encryption or `OTEL_EXPORTER_OTLP_HEADERS`.
- The chart sets the ports, the key and certificate file paths, the storage driver, the `*_S3_ENDPOINT`, `*_S3_REGION`, `*_S3_BUCKET` and `*_MASTER_KEY_DRIVER`, `_URL` and `_NAME` variables and `API_DEVICES_URL`, and refuses them in an `env` value.
- It also refuses, in an `env` value, a secret variable, a value that is not a string, so quote numbers and `true`, and any `*_STORAGE_DRIVER`, since pods share no folder.
- For a Helm release named `kourou`, the chart creates the Deployments, ClusterIP Services and NetworkPolicies `kourou-api` (port 3100), `kourou-devices` (3101) and `kourou-admin` (3102), and the Job `kourou-migrate`, which runs `migrate up` before each install and upgrade changes any pod.
- The NetworkPolicies let any source reach the two API ports, and only `admin.allowedFrom` reach the admin port.
- The pods meet the `restricted` Pod Security Standard.
- The chart creates no Secret, Ingress, database or bucket.

## Rate limits

- A rate is `<count>/[<n>]<s|m|h>`, such as `600/m` or `600/5m`, or `off` to disable it.
- A rate `N/P` allows a burst of `N` requests, then one more every `P/N`, so `600/5m` allows the pace of `120/m` with a larger burst.
- The address limits and the operator certificate limit live in memory per instance, so `N` instances of a process allow up to `N` times the budget.
- Service account and organization budgets are counted in the database and shared by every services API replica.
- Give every services API replica the same `API_RATE_LIMIT_*` values, since each distinct rate has its own count.
- A changed rate starts full.
- Behind a proxy, list it in `API_TRUSTED_PROXIES` and `DEVICES_TRUSTED_PROXIES`, or every client shares the proxy's address and its budget.
- From a listed proxy, the client IP is the rightmost `X-Forwarded-For` hop not in the list, and the header is ignored from any other peer.
- Clients of one IPv6 /64 share a budget.
- Set `API_RATE_LIMIT_IP` to `off` only when the services API is reachable from a private network or an address allow-list alone, since a request with an unknown key then costs a database query with no limit.
