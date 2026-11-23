# Infra

## Deployment parity

- The Helm chart and the production compose file are not built yet: until the Deployment card lands, a runtime change lands in `.devcontainer/compose.yaml` and the env var table of `docs/ARCHITECTURE.md`.
- `.devcontainer/compose.yaml` holds only development values, never a production secret.
- A change to a service's runtime requirements (env var, volume, port, healthcheck, new service) lands in the same change in the Helm chart and in the compose file.
- Declare secrets and host-specific values as Helm values and as `${VAR}` in compose, and pass a secret as a Kubernetes `Secret`.
- Set plain constants (paths, ports) directly in the chart templates and the compose file.

## Service exposure

- Expose only the API to the public network.
- Keep Postgres, the S3 storage and the worker on a private network and never publish their ports.
- Runner containers get no network at all.
