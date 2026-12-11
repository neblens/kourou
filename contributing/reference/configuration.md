# Configuration

This page covers what the code alone does not say about configuring Kourou: which settings are secrets, and how rate limits are written and applied. The API, the devices API and the admin process read every setting from environment variables, in `server/api/cmd/api/main.go`, `server/devices/cmd/devices/main.go` and `server/admin/cmd/admin/main.go`, plus the standard `OTEL_*` variables that the OpenTelemetry SDK reads itself. Development values live in `.devcontainer/compose.yaml`, production ones in `cli/kouadm/cmd/compose.yaml`, which `kouadm compose init` writes into an operator's install, and how to run a real install is in [deployment](../operations/deployment.md).

Each setting is prefixed with its process (`API_`, `DEVICES_`, `ADMIN_`, or `MIGRATE_` for `admin migrate`), so all processes can share one environment, which is what lets one command start them together in development. The `OTEL_*` variables stay shared and unprefixed, except that each process always reports as `kourou-api`, `kourou-devices` or `kourou-admin`: a service name set through `OTEL_SERVICE_NAME` or `OTEL_RESOURCE_ATTRIBUTES` is ignored, so the two never merge in a collector.

A process checks its configuration at startup and refuses to start on an invalid value, naming the variable, rather than running half configured.

## Secrets

Pass these from a secret store rather than writing them in a file:

- `API_LINK_SIGNING_KEY`, the path to the private key that signs every upload and download link, which only the API holds: rotating the pair voids every open link at once, see [signed links](../architecture/security.md#signed-links).
- `API_S3_ACCESS_KEY_ID` and `API_S3_SECRET_ACCESS_KEY`, the storage credentials with write access, which only the API holds, and `DEVICES_S3_ACCESS_KEY_ID` and `DEVICES_S3_SECRET_ACCESS_KEY`, which should be read-only.
- `API_DATABASE_URL`, `DEVICES_DATABASE_URL`, `ADMIN_DATABASE_URL` and `MIGRATE_DATABASE_URL`, when they carry a password.
- `MIGRATE_API_PASSWORD`, `MIGRATE_DEVICES_PASSWORD` and `MIGRATE_ADMIN_PASSWORD`, the passwords `admin migrate up` gives the three logins.
- `ADMIN_TLS_KEY`, the admin process's private key.
- `OTEL_EXPORTER_OTLP_HEADERS`, which often carries the collector's credentials.

These are not secrets, though a deployment sets them:

- `DEVICES_LINK_PUBLIC_KEY`, the path to the public key that verifies links, which cannot mint one.
- `API_DEVICES_URL`, the root of the devices surface that minted download links point at, which must be `https`, or `http` to localhost.

Both link key variables are paths to PEM files, an ML-DSA-44 key (PKCS#8 private, PKIX public), and any other key type is refused at startup. `kouadm certs link-keys` writes the pair, see [deployment.md](../operations/deployment.md#link-keys).

## Rate limits

Each process limits request rates in memory: the API per client IP and per service account and tier, the devices API per client IP only, the admin process per client certificate, see [rate limits](http-api.md#rate-limits).

### Rate syntax

- A rate is `<count>/[<n>]<s|m|h>`, such as `600/m` or `600/5m`, or `off` to disable it.
- A rate `N/P` allows a burst of N requests, then one more every P/N, so `600/5m` allows the same pace as `120/m` with a larger burst.
- Limits live in memory per instance, so N instances allow up to N times the budget.

### Client IP behind a proxy

- Behind a proxy, list it in `API_TRUSTED_PROXIES` and `DEVICES_TRUSTED_PROXIES`, or every client shares the proxy's address and its budget.
- From a listed proxy, the API and the devices API take the client IP as the rightmost `X-Forwarded-For` hop not in the list, and ignores the header from any other peer.
- A hop the API cannot read falls back to the proxy's address.
- Clients of one IPv6 /64 share a budget.
