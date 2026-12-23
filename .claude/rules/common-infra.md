# Infra

## Deployment parity

- A runtime change lands in `.devcontainer/compose.yaml`, in `cli/kouadm/cmd/compose.yaml`, which `kouadm compose init` embeds, in the Helm chart `charts/kourou/`, and in `docs/src/content/docs/operate/guides/custom-deployment/configuration.md`.
- An optional environment variable needs no change in the chart, whose `env` maps take any, unless `chart-test.sh` finds it is a secret the maps accept.
- OpenBao ships in `cli/kouadm/cmd/compose.yaml` as the service `bao`, the default key service unless `MASTER_KEY_URL` names another host.
- `bao` is the only key service in a Compose project that `kouadm` starts, unlocks or backs up.
- `.devcontainer/compose.yaml` holds only development values, never a production secret.
- A change to a service's runtime requirements (env var, volume, port, healthcheck, new service) lands in the same change in the Helm chart and in the compose file.
- Declare host-specific values as Helm values and as `${VAR}` in compose, and take a secret from a Kubernetes `Secret` the operator creates, never from a Helm value.
- Set plain constants (paths, ports) directly in the chart templates and the compose file.

## Service exposure

- Expose only the devices API to the public network: the services API may stay on a private network or behind an address allow-list.
- Keep Postgres and the S3 storage on a private network and never publish their ports.

## CI

- Run every backing service a CI job needs (Postgres, S3 storage, OpenBao) as an entry under the job's `services`, never as a `docker run` step, except in the `kubernetes` job, which runs them in its cluster to test that they are isolated.
- When a service needs a file from the repository, bind-mount its folder from `${{ github.workspace }}` and restart the service with `docker restart ${{ job.services.<name>.id }}` right after checkout.
