# Configuration

This page is for contributors adding or changing a setting. Every variable, its default, which ones are secrets and the rate syntax are published in the [configuration reference](https://kourou.neblens.com/operate/guides/custom-deployment/configuration/), which a change to a setting updates in the same change.

The API, the devices API and the admin process read every setting from environment variables, in `server/api/cmd/api/main.go`, `server/devices/cmd/devices/main.go` and `server/admin/cmd/admin/main.go`, plus the standard `OTEL_*` variables that the OpenTelemetry SDK reads itself. Development values live in `.devcontainer/compose.yaml`, and production ones in `cli/kouadm/cmd/compose.yaml`, which `kouadm compose init` writes into an operator's install.

- Each setting is prefixed with its process (`API_`, `DEVICES_`, `ADMIN_`, or `MIGRATE_` for `admin migrate`), so all processes share one environment, which is what lets one command start them together in development.
- Each process always reports as `kourou-api`, `kourou-devices` or `kourou-admin`, ignoring `OTEL_SERVICE_NAME`, so the processes never merge in a collector.
- A process checks its configuration at startup and refuses to start on an invalid value, naming the variable, rather than running half configured.
- Both link key variables are paths to PEM files of an ML-DSA-44 key, PKCS#8 for the private one and PKIX for the public one, and any other key type is refused at startup.
- Behind a proxy, an `X-Forwarded-For` hop the API cannot read falls back to the proxy's address.
