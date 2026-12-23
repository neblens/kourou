---
title: Start a Compose install
description: Set up or unlock the OpenBao of a Compose install, apply its migrations, start it, and check that the services API and the devices API answer.
sidebar:
  order: 2
---

Starts an install made by [create a Compose install](/operate/reference/client/compose/create-a-compose-install/): it sets up or unlocks its key service when needed, applies the migrations, starts it, and checks that the services API and the devices API answer.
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

## What it does first

It depends on the install:

| Install                                                                                                              | What `up` does                                                                                                                                 |
| -------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------- |
| No key service in `.env`, and a database that never used a master key, as on a new install or one upgraded from v0.1 | Sets up the OpenBao of the Compose file, shows its unseal key and root token once, asks for both back, encrypts the stored secrets and starts. |
| OpenBao of the Compose file                                                                                          | Unlocks it when locked, replaces missing or refused tokens, and starts.                                                                        |
| Your own key service, or another key in the shipped OpenBao                                                          | Refuses while a `*_MASTER_KEY_*` variable is empty, then starts. It never asks for a root token.                                               |
| An empty OpenBao while a master key was used                                                                         | Refuses, see [Recover the OpenBao of a Compose install](/operate/guides/install/recover-openbao/).                                             |
| A Compose file from an older release                                                                                 | Starts it as it is, and suggests [`kouadm compose update`](/operate/reference/client/compose/update-a-compose-install/).                       |

The OpenBao of the Compose file is the service `bao`, used when `.env` sets the `transit` driver and `API_MASTER_KEY_URL` points at `bao`.
Any other key service is your own, even one in the same Compose project: `kouadm` does not start it separately, unlock it or back it up.
With your own key service, when a grant step is pending, as on a first start, run the migration with its token first, then `up`:

```sh
MIGRATE_MASTER_KEY_TOKEN=<migrate_token> docker compose run --rm migrate
```

`<migrate_token>` is the token that step 2 of [Grant the token policies](/operate/guides/custom-deployment/encrypt-builds-at-rest/#grant-the-token-policies) prints.

## Prompts

`up` asks only for what it needs, and the root token at most once per run.
Nothing shows as you paste.

| Prompt                                                                                                         | When                                                                                                                                                                                            |
| -------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `OpenBao is locked: paste its unseal key, nothing shows as you paste.`, then OpenBao's own prompt              | OpenBao is locked, as after a restart of the host or its setup.                                                                                                                                 |
| `Paste the OpenBao root token, nothing shows as you paste: `                                                   | OpenBao is being set up, or a token is missing or refused.                                                                                                                                      |
| `The migration needs new rights on the master key: paste the OpenBao root token, nothing shows as you paste: ` | The migration needs the root token, and this run has not asked for it yet, as after an upgrade. It writes the `kourou-migrate` policy and a 15-minute token with it that no renewal can extend. |

Every prompt needs a terminal, and setting OpenBao up also needs standard error to be one.
When there is nothing to ask, `up` runs without a terminal.
The unseal key goes straight to OpenBao, and `kouadm` writes neither the unseal key nor the root token anywhere.

## Setting OpenBao up

On an install with no key service, `up` starts Postgres, adds `openbao` to `COMPOSE_PROFILES` in `.env`, and initializes OpenBao with one unseal key, which prints that key and the root token on standard error.
With the root token, it turns on the `transit` engine if needed, creates the master key `kourou` and four tokens valid for 768 hours: one for each API, one for the admin process, whose policy `kourou-admin` can read the key and encrypt, never decrypt, and one for [`compose backup`](/operate/reference/client/compose/back-up-a-compose-install/), whose policy `kourou-backup` can only read `sys/storage/raft/snapshot`.
It then stops the services API, the devices API and the admin process, and writes these variables to `.env`:

| Variable                                                                        | Value                        |
| ------------------------------------------------------------------------------- | ---------------------------- |
| `COMPOSE_PROFILES`                                                              | Its profiles, and `openbao`. |
| `API_MASTER_KEY_DRIVER`, `DEVICES_MASTER_KEY_DRIVER`, `ADMIN_MASTER_KEY_DRIVER` | `transit`                    |
| `API_MASTER_KEY_URL`, `DEVICES_MASTER_KEY_URL`, `ADMIN_MASTER_KEY_URL`          | `http://bao:8200/v1/transit` |
| `API_MASTER_KEY_NAME`, `DEVICES_MASTER_KEY_NAME`, `ADMIN_MASTER_KEY_NAME`       | `kourou`                     |
| `API_MASTER_KEY_TOKEN`, `DEVICES_MASTER_KEY_TOKEN`, `ADMIN_MASTER_KEY_TOKEN`    | The tokens it creates.       |
| `BACKUP_MASTER_KEY_TOKEN`                                                       | The token it creates.        |

Every other line, the file's mode and its owner are kept.
Once a master key was used, it checks that the key exists and never creates one.

Run it again after an interruption: it resumes where it stopped, never creates a second master key, and does not show the unseal key or the root token again.
When it stops after it has stopped Kourou, Kourou stays stopped until a rerun finishes.

## Example

```sh
kouadm compose up kourou
```

```txt
Compose project kourou started: the services API and the devices API answer.
```

## Output

The line above on standard output, once both APIs answer.
When the run set OpenBao up on an install that had no key service, these lines follow:

```txt
OpenBao is set up: Kourou stores every new build encrypted.
Next:
  back up with sudo kouadm compose backup kourou <archive> at least every 32 days, or its token expires: the archive copies OpenBao but not its unseal key, so keep that key apart from it
```

The prompts, the keys of OpenBao, the progress of Docker Compose and everything else go to standard error.
For each refused token, standard error also says `<variable> expired or was revoked: this command replaces it.`
When only `BACKUP_MASTER_KEY_TOKEN` is missing or refused and no root token is entered, `up` says the token is not replaced and starts Kourou, which never uses it: backups fail until you run `up` again from a terminal and paste the root token.
On an older Compose file, it says `<dir> has a Compose file from an older release, so Kourou starts as it is: run kouadm compose update <dir> to change it.`

## Errors

The other `kouadm compose` commands share several of these errors.

| Message                                                                                                                                                                              | When                                                                                                                                                                                                                    |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `<dir> is not a Compose install from kouadm compose init`                                                                                                                            | `<dir>` lacks `compose.yaml` or `.env`, or one is not a regular file.                                                                                                                                                   |
| `read the Compose project: ...`                                                                                                                                                      | Docker Compose cannot read the project, or it holds no service.                                                                                                                                                         |
| `<dir> turns OpenBao on in .env, but Compose leaves it out: remove COMPOSE_PROFILES from your shell, or run kouadm compose update <dir> if its Compose file has no bao service`      | Your shell sets `COMPOSE_PROFILES` without `openbao`, which overrides `.env`.                                                                                                                                           |
| `<dir> uses a master key of your own but leaves <variables> empty: set each in .env, then run kouadm compose up <dir>`                                                               | The master key you manage yourself lacks a setting.                                                                                                                                                                     |
| `standard error is not a terminal, where OpenBao shows its keys: run this command from a terminal`, `find a terminal: ...: run this command from a terminal`                         | OpenBao has to be set up, and there is no terminal.                                                                                                                                                                     |
| `start the database: ...`                                                                                                                                                            | Postgres did not start, for the reason printed above the message.                                                                                                                                                       |
| `find whether the database already uses a master key: ...`                                                                                                                           | Postgres refused the question, for the reason printed above the message.                                                                                                                                                |
| `<dir>/.env is owned by <uid>:<gid>, which this user cannot keep, ...`                                                                                                               | `.env` belongs to another user: run the command as that user or with `sudo`.                                                                                                                                            |
| `start OpenBao: ...`                                                                                                                                                                 | Docker Compose could not start OpenBao.                                                                                                                                                                                 |
| `read the state of OpenBao: ...`                                                                                                                                                     | The `bao` service did not answer as OpenBao does.                                                                                                                                                                       |
| `OpenBao is empty while this install already used a master key, so its volume was lost, ...`                                                                                         | The message points to [Recover the OpenBao of a Compose install](/operate/guides/install/recover-openbao/).                                                                                                             |
| `initialize OpenBao: ...`                                                                                                                                                            | OpenBao could not be initialized.                                                                                                                                                                                       |
| `unlock OpenBao: ...: this takes a terminal and the unseal key OpenBao printed when it was set up`                                                                                   | OpenBao refused the key, or there is no terminal. While OpenBao is being set up, it ends with `; if you did not save that key, start over with the guide Recover the OpenBao of a Compose install`.                     |
| `renew <variable>: ...`                                                                                                                                                              | A token could not be checked, for another reason than a refusal.                                                                                                                                                        |
| `read the root token: ...`                                                                                                                                                           | No root token was entered, and more than the backup token needs it.                                                                                                                                                     |
| `find the master key with the root token: OpenBao refused the token`                                                                                                                 | The install already used a master key, and the root token is wrong: run the command again and paste the root token, not the unseal key.                                                                                 |
| `find the master key kourou: ...: this OpenBao is not the one that encrypted your builds, ...`                                                                                       | [Load a copy](/operate/guides/install/recover-openbao/#load-a-copy-by-hand) of the right OpenBao.                                                                                                                       |
| `create the master key with the root token: ...`                                                                                                                                     | OpenBao refused the root token, or could not create the key. Run the command again and paste the root token. If you did not save it, [start over](/operate/guides/install/recover-openbao/#start-over-after-lost-keys). |
| `create <variable> with the root token: ...`                                                                                                                                         | OpenBao could not create this token.                                                                                                                                                                                    |
| `have the migration write the policies of the tokens again: ...`                                                                                                                     | Postgres refused the change.                                                                                                                                                                                            |
| `stop Kourou before it uses its new settings: ...`                                                                                                                                   | `docker compose stop` failed, and `.env` holds no new token.                                                                                                                                                            |
| `...: Kourou is stopped, rerun this command to finish`                                                                                                                               | `.env` could not be written.                                                                                                                                                                                            |
| `<dir> does not use the settings written to .env, so Kourou is not started: remove the MASTER_KEY variables from your shell and from compose.override.yaml, then rerun this command` | Your shell or `compose.override.yaml` overrides `.env`.                                                                                                                                                                 |
| `create the migration's token with the root token: ...`                                                                                                                              | OpenBao refused the root token, or could not write the policy or create the token.                                                                                                                                      |
| `<dir> sets <variable> to another master key than the one kouadm manages: ...`                                                                                                       | The migration needs new rights, and the project points the OpenBao settings elsewhere.                                                                                                                                  |
| `apply the migrations: ...`                                                                                                                                                          | The migration failed, for the reason printed above the message.                                                                                                                                                         |
| `start the install: ...`                                                                                                                                                             | `docker compose up -d` failed.                                                                                                                                                                                          |
| `<url> does not answer: run docker compose logs <service> in <dir> to see why: ...`                                                                                                  | The services API, the devices API or OpenBao did not answer within 2 minutes. A `403` in the logs of `api` or `devices` means OpenBao refuses a token, which `kouadm compose up <dir>` replaces.                        |

`<variable>` is `API_MASTER_KEY_TOKEN`, `DEVICES_MASTER_KEY_TOKEN`, `ADMIN_MASTER_KEY_TOKEN` or `BACKUP_MASTER_KEY_TOKEN`, except for the settings `uses a master key of your own` and `another master key` name.
Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
