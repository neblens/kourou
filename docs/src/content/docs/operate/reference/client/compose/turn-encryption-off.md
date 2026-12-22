---
title: Turn encryption off
description: Turn encryption off on a Compose install that runs its own OpenBao, and restart Kourou without it.
sidebar:
  order: 11
---

Turns encryption off and restarts Kourou without OpenBao, on a Compose install with [OpenBao in the project](/operate/reference/client/compose/start-a-compose-install/#with-openbao-in-the-project).
It refuses while an encrypted build, upload in progress or subscription is left.
It runs on the Docker host, through `docker compose`, asks for no key, token or confirmation, needs no terminal, and works with OpenBao locked.
[Turn encryption off](/operate/guides/install/turn-encryption-off/) walks through it, with the steps for the teams calling Kourou.

```sh
kouadm compose bao disable <dir>
```

## Arguments

| Argument | Required | Description                                              |
| -------- | -------- | -------------------------------------------------------- |
| `<dir>`  | yes      | The install's folder, holding `compose.yaml` and `.env`. |

It reads the resolved Compose project, so `.env` and `compose.override.yaml` both count.

## What it does

1. Checks that the project runs its own OpenBao, and that no master key variable of either API is set outside `.env`.
2. Starts Postgres if it is stopped.
3. Counts the encrypted builds, uploads in progress and subscriptions, and refuses if there is any, before it stops or changes anything.
4. Stops the services API and counts again, to catch what was created in between. If it then refuses, it starts the services API again.
5. Removes from `.env` every variable starting with `API_MASTER_KEY_`, `DEVICES_MASTER_KEY_`, `MIGRATE_MASTER_KEY_` or `BACKUP_MASTER_KEY_`, tokens included, and `openbao` from `COMPOSE_PROFILES`, keeping the other profiles.
6. Applies the migrations, starts Kourou and checks that the services API and the devices API answer.
7. Removes the `bao` container and keeps its volume.

It does not revoke the tokens it removes from `.env`, which expire 32 days after their last renewal.

## Example

```sh
kouadm compose bao disable kourou
```

```txt
Compose project kourou started: the services API and the devices API answer.
Encryption is off: Kourou stores every new build and subscription secret in plaintext.
OpenBao is removed and its volume is kept: with it and the same unseal key, kouadm compose bao configure kourou turns encryption on again.
```

While something encrypted is left, it answers instead, with one line per organization holding any:

```txt
kourou still stores encrypted data, so encryption stays on:
  <organization_name> (<organization_id>): builds: 1, uploads in progress: 0, subscriptions: 2
have each organization delete these builds and subscriptions and cancel these uploads, an expired one clearing within 10 minutes while Kourou runs, then rerun this command
```

`<organization_name>` and `<organization_id>` are the organization's name and id.

## Output

On standard output, once both APIs answer, the lines above.
The progress of Docker Compose and errors go to standard error.

## Errors

Every error exits with status 1.

| Message                                                                                                                                                                    | When                                                                                                                                                                            |
| -------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `<dir> runs no OpenBao of its own, so this command has nothing to turn off: if an earlier run was cut off, finish it with kouadm compose up <dir>`                         | Encryption is off, or the key service is external. After a cut-off run, also remove the container with `docker compose --project-directory <dir> --profile openbao rm -sf bao`. |
| `<dir> gets <variable> from outside .env, so encryption stays on: remove the MASTER_KEY variables from your shell and from compose.override.yaml, then rerun this command` | Your shell or `compose.override.yaml` sets a master key variable. Nothing is changed.                                                                                           |
| `start Postgres: ...`                                                                                                                                                      | Docker Compose could not start Postgres. Nothing is changed.                                                                                                                    |
| `<dir> still stores encrypted data, so encryption stays on: ...`                                                                                                           | An encrypted build, upload in progress or subscription is left. `.env` is not changed.                                                                                          |
| `count what is encrypted: ...: encryption stays on`                                                                                                                        | The database could not be read, as on an install that was never started. `.env` is not changed.                                                                                 |
| `stop the services API: ...`                                                                                                                                               | `docker compose stop api` failed. The services API is started again.                                                                                                            |
| `<dir>/.env is owned by <uid>:<gid>, which this user cannot keep, ...`                                                                                                     | `.env` belongs to another user: run the command as that user or with `sudo`. The services API is started again, as after any failed write.                                      |
| `start the services API again: ...`                                                                                                                                        | Printed after another error when `docker compose start api` also failed: start it yourself.                                                                                     |
| `...: encryption is off in .env, but Kourou did not restart: fix what is printed above, then <finish>`                                                                     | The migration or the start failed, or an API did not answer within 2 minutes.                                                                                                   |
| `remove OpenBao: ...: Kourou runs without encryption: to finish, <finish>`                                                                                                 | The `bao` container could not be removed.                                                                                                                                       |

`<finish>` is `run kouadm compose up <dir>, then docker compose --project-directory <dir> --profile openbao rm -sf bao`.

Errors reading the install are those of [start a Compose install](/operate/reference/client/compose/start-a-compose-install/#errors).
Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
