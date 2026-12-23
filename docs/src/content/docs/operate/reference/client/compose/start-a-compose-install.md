---
title: Start a Compose install
description: Apply the migrations of a Compose install, start it, and check that the services API and the devices API answer.
sidebar:
  order: 2
---

Applies the migrations of an install made by [create a Compose install](/operate/reference/client/compose/create-a-compose-install/), starts it, and checks that the services API and the devices API answer.
It runs on the Docker host, through `docker compose`, and needs no `sudo`.

```sh
kouadm compose up <dir>
```

## Arguments

| Argument | Required | Description                                              |
| -------- | -------- | -------------------------------------------------------- |
| `<dir>`  | yes      | The install's folder, holding `compose.yaml` and `.env`. |

It reads the resolved Compose project, so `.env` and `compose.override.yaml` both count.
It runs `docker compose run --rm migrate`, then `docker compose up -d`, then waits up to 2 minutes for each of the services API and the devices API to answer `/healthz`.
It asks from inside the `postgres` container, so the check works whatever address or proxy you set.

## With OpenBao in the project

When `.env` sets the `transit` driver and `API_MASTER_KEY_URL` points at `bao`, the OpenBao service of the install's Compose file, `up` first starts Postgres and OpenBao.
[`kouadm compose bao configure`](/operate/reference/client/compose/set-up-openbao/) sets that service up.
Then `up` asks only for what it needs:

- When OpenBao is locked, it prints `OpenBao is locked: paste its unseal key, nothing shows as you paste.` and lets OpenBao ask for the key, which goes straight to OpenBao.
- Only when the migration needs new rights on the master key, or must encrypt subscription secrets or storage location key pairs stored in plaintext, it asks `The migration needs new rights on the master key: paste the OpenBao root token, nothing shows as you paste: `.
  It then writes the `kourou-migrate` policy, creates a 15-minute token with it that no renewal can extend, and runs the migration again.
  The root token is written nowhere.

Both prompts need a terminal; when there is nothing to ask, `up` runs without one.

Any other key service is external, even one in the same Compose project: `kouadm` does not start it separately, unlock it or back it up.
With an external key service, `up` never asks.
When a grant step is pending, run the migration with its token first, then `up`:

```sh
MIGRATE_MASTER_KEY_TOKEN=<migrate_token> docker compose run --rm migrate
```

`<migrate_token>` is the token that step 2 of [Grant the token policies](/operate/guides/custom-deployment/encrypt-builds-at-rest/#grant-the-token-policies) prints.

## Example

```sh
kouadm compose up kourou
```

```txt
Compose project kourou started: the services API and the devices API answer.
```

## Output

The line above on standard output, once both APIs answer.
The progress of Docker Compose and everything else `kouadm` prints go to standard error.

## Errors

The other `kouadm compose` commands share several of these errors.

| Message                                                                                                                                                                         | When                                                                                                                                                                                                        |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `<dir> is not a Compose install from kouadm compose init`                                                                                                                       | `<dir>` lacks `compose.yaml` or `.env`, or one is not a regular file.                                                                                                                                       |
| `read the Compose project: ...`                                                                                                                                                 | Docker Compose cannot read the project, or it holds no service.                                                                                                                                             |
| `<dir> turns OpenBao on in .env, but Compose leaves it out: remove COMPOSE_PROFILES from your shell, or run kouadm compose update <dir> if its Compose file has no bao service` | Your shell sets `COMPOSE_PROFILES` without `openbao`, which overrides `.env`.                                                                                                                               |
| `start OpenBao: ...`                                                                                                                                                            | Docker Compose could not start Postgres and OpenBao.                                                                                                                                                        |
| `read the state of OpenBao: ...`                                                                                                                                                | The `bao` service did not answer as OpenBao does.                                                                                                                                                           |
| `unlock OpenBao: ...: this takes a terminal and the unseal key OpenBao printed when it was set up`                                                                              | OpenBao refused the key, or there is no terminal.                                                                                                                                                           |
| `read the root token: ...`                                                                                                                                                      | No root token was entered.                                                                                                                                                                                  |
| `create the migration's token with the root token: ...`                                                                                                                         | OpenBao refused the root token, or could not write the policy or create the token.                                                                                                                          |
| `apply the migrations: ...`                                                                                                                                                     | The migration failed, for the reason printed above the message.                                                                                                                                             |
| `start the install: ...`                                                                                                                                                        | `docker compose up -d` failed.                                                                                                                                                                              |
| `<url> does not answer: run docker compose logs <service> in <dir> to see why: ...`                                                                                             | The services API, the devices API or OpenBao did not answer within 2 minutes. A `403` in the logs of `api` or `devices` means OpenBao refuses a token, which `kouadm compose bao configure <dir>` replaces. |

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
