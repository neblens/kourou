# Configuration

This page covers what the code alone does not say about configuring Kourou: which settings are secrets, and how rate limits are written and applied. The API and the admin process read every setting from environment variables, in `server/api/cmd/api/main.go` and `server/admin/cmd/admin/main.go`, plus the standard `OTEL_*` variables that the OpenTelemetry SDK reads itself. Development values live in `.devcontainer/compose.yaml`, and how to run a real install is in [deployment](../operations/deployment.md).

A process checks its configuration at startup and refuses to start on an invalid value, naming the variable, rather than running half configured.

## Secrets

Pass these from a secret store rather than writing them in a file:

- `LINK_KEY`, which signs every upload and download link: rotating it voids every open link at once, the way to cut off links a withdrawn account handed out, see [signed links](../architecture/security.md#signed-links).
- `S3_ACCESS_KEY_ID` and `S3_SECRET_ACCESS_KEY`, the storage credentials, which only the API holds.
- `DATABASE_URL`, when it carries a password, for each process and for `migrate`.
- `ADMIN_TLS_KEY`, the admin process's private key.
- `OTEL_EXPORTER_OTLP_HEADERS`, which often carries the collector's credentials.

## Rate limits

Each process limits request rates in memory: the API per client IP and per service account and tier, the admin process per client certificate, see [rate limits](http-api.md#rate-limits).

### Rate syntax

- A rate is `<count>/[<n>]<s|m|h>`, such as `600/m` or `600/5m`, or `off` to disable it.
- A rate `N/P` allows a burst of N requests, then one more every P/N, so `600/5m` allows the same pace as `120/m` with a larger burst.
- Limits live in memory per instance, so N instances allow up to N times the budget.

### Client IP behind a proxy

- Behind a proxy, list it in `TRUSTED_PROXIES`, or every client shares the proxy's address and its budget.
- From a listed proxy, the API takes the client IP as the rightmost `X-Forwarded-For` hop not in the list, and ignores the header from any other peer.
- A hop the API cannot read falls back to the proxy's address.
- Clients of one IPv6 /64 share a budget.
