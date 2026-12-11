# Infra

## Deployment parity

- The Helm chart is not built yet: until it lands, a runtime change lands in `.devcontainer/compose.yaml`, in the production compose file `cli/kouadm/cmd/compose.yaml` that `kouadm compose init` embeds, and in `contributing/reference/configuration.md`.
- `.devcontainer/compose.yaml` holds only development values, never a production secret.
- A change to a service's runtime requirements (env var, volume, port, healthcheck, new service) lands in the same change in the Helm chart and in the compose file.
- Declare secrets and host-specific values as Helm values and as `${VAR}` in compose, and pass a secret as a Kubernetes `Secret`.
- Set plain constants (paths, ports) directly in the chart templates and the compose file.

## Service exposure

- Expose only the devices API to the public network: the services API may stay on a private network or behind an address allow-list.
- Keep Postgres and the S3 storage on a private network and never publish their ports.
