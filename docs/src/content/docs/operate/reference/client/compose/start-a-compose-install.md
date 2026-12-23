---
title: Start a Compose install
description: Set up or unlock the OpenBao of a Compose install, apply its migrations, start it, and check that the services API and the devices API answer.
sidebar:
  order: 2
---

Starts an install made by [create a Compose install](/operate/reference/client/compose/create-a-compose-install/): it sets up or unlocks its OpenBao when needed, applies the migrations, starts it, checks that the services API and the devices API answer, and registers its [first operator](#first-operator).
It runs on the Docker host, through `docker compose`, as a user who can use Docker, and needs no `sudo`.

```sh
kouadm compose up <dir>
```

## Arguments

| Argument | Required | Description                                              |
| -------- | -------- | -------------------------------------------------------- |
| `<dir>`  | yes      | The install's folder, holding `compose.yaml` and `.env`. |

It reads the resolved Compose project, so `.env` and `compose.override.yaml` both count.
After [its OpenBao](#what-it-does-first), it:

1. When the `secrets` or `storage` folder is not owned by user `65532`, which the images run as, gives it to that user and group, with everything in it, through a one-off root container of the `postgres` service.
   It leaves both folders alone when `compose.override.yaml` sets `user` on the `api` service.
2. Runs `docker compose run --rm migrate`, then `docker compose up -d`.
3. Waits up to 2 minutes for each of the services API and the devices API to answer `/healthz`, asking from inside the `postgres` container, so the check works whatever address or proxy you set.
4. Registers the [first operator](#first-operator).

## What it does first

It depends on the install:

| Install                                                | What `up` does                                                                                                                                                       |
| ------------------------------------------------------ | -------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Bundled OpenBao: `MASTER_KEY_URL` unset                | [Sets it up](#setting-openbao-up) the first time, then unlocks it when locked and replaces missing or refused tokens.                                                |
| Your own key service: `MASTER_KEY_URL` on another host | Refuses while `API_MASTER_KEY_TOKEN`, `DEVICES_MASTER_KEY_TOKEN` or `ADMIN_MASTER_KEY_TOKEN` is empty. It never asks for a root token and starts no `bao` container. |
| A v0.1 Compose file                                    | Refuses, changing and stopping nothing: run [`kouadm compose update`](/operate/reference/client/compose/update-a-compose-install/) first.                            |

The bundled OpenBao is the service `bao`.
Any other key service is your own, even one in the same Compose project: `kouadm` does not unlock it or back it up.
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

On an install with no token yet, `up` starts Postgres and initializes OpenBao with one unseal key, which prints that key and the root token on standard error.
With the root token, it turns on the `transit` engine if needed, creates the master key `kourou` and four tokens valid for 768 hours: one for each API, one for the admin process, whose policy `kourou-admin` can read the key and encrypt, never decrypt, and one for [`compose backup`](/operate/reference/client/compose/back-up-a-compose-install/), whose policy `kourou-backup` can only read `sys/storage/raft/snapshot`.
It then stops the services API, the devices API and the admin process, and writes the four tokens to `.env`, as `API_MASTER_KEY_TOKEN`, `DEVICES_MASTER_KEY_TOKEN`, `ADMIN_MASTER_KEY_TOKEN` and `BACKUP_MASTER_KEY_TOKEN`.
Every other line, the file's mode and its owner are kept.
Once a master key was used, it checks that the key exists and never creates one.

Run it again after an interruption: it resumes where it stopped, never creates a second master key, and does not show the unseal key or the root token again.
When it stops after it has stopped Kourou, Kourou stays stopped until a rerun finishes.

## First operator

When `.env` sets `OPERATOR_PROFILE`, as [`compose init`](/operate/reference/client/compose/create-a-compose-install/) does, and the database holds no operator, revoked ones included, `up` registers that profile as [`kouadm operators link`](/operate/reference/client/operators/link-an-operator/) does.
It looks for the profile in the home of the user running it, or in `--home`.
When that home does not hold it, as when the profile stays with the CA, or holds one of the same name for another install, `up` succeeds and prints on standard output:

```txt
No operator is registered yet, and <home> holds no profile <name> issued by the CA of this install.
On the machine that holds it, run kouadm operators link <name> --output sql --ca <ca.pem>, then run the statement it prints in the install's database.
```

## Example

```sh
kouadm compose up kourou
```

```txt
Compose project kourou started: the services API and the devices API answer.
```

## Output

The line above on standard output, once both APIs answer.
When the run registers the first operator, `Operator profile <name> registered.` follows.
When `.env` had no token before the run, these lines come last:

```txt
OpenBao is set up: Kourou stores every new build encrypted.
Next:
  back up with sudo kouadm compose backup kourou <archive> at least every 32 days, or its token expires: the archive copies OpenBao but not its unseal key, so keep that key apart from it
```

The prompts, the keys of OpenBao, the progress of Docker Compose and everything else go to standard error.
For each refused token, standard error also says `<variable> expired or was revoked: this command replaces it.`
When only `BACKUP_MASTER_KEY_TOKEN` is missing or refused and no root token is entered, `up` says the token is not replaced and starts Kourou, which never uses it: backups fail until you run `up` again from a terminal and paste the root token.

## Errors

The other `kouadm compose` commands share several of these errors.

| Message                                                                                                                                                              | When                                                                                                                                                                                                                    |
| -------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `<dir> is not a Compose install from kouadm compose init`                                                                                                            | `<dir>` lacks `compose.yaml` or `.env`, or one is not a regular file.                                                                                                                                                   |
| `read the Compose project: ...`                                                                                                                                      | Docker Compose cannot read the project, or it holds no service.                                                                                                                                                         |
| `<dir> has a Compose file from an older release, without the key service every install needs: run kouadm compose update <dir> first`                                 | The Compose file is from v0.1. Nothing is changed or stopped.                                                                                                                                                           |
| `<dir> points its <service> service at another master key than the one kouadm manages: remove MASTER_KEY_URL and MASTER_KEY_NAME from .env and from your shell, ...` | The services API's URL points at `bao`, but the URL or key name of one service is not the default.                                                                                                                      |
| `<dir> uses a key service of your own but leaves <variables> empty: set each in .env, then run kouadm compose up <dir>`                                              | A process token of your own key service is missing.                                                                                                                                                                     |
| `standard error is not a terminal, where OpenBao shows its keys: run this command from a terminal`, `find a terminal: ...: run this command from a terminal`         | OpenBao has to be set up, and there is no terminal.                                                                                                                                                                     |
| `start the database: ...`                                                                                                                                            | Postgres did not start, for the reason printed above the message.                                                                                                                                                       |
| `find whether the database already uses a master key: ...`                                                                                                           | Postgres refused the question, for the reason printed above the message.                                                                                                                                                |
| `<dir>/.env is owned by <uid>:<gid>, which this user cannot keep, ...`                                                                                               | `.env` belongs to another user: run the command as that user or with `sudo`.                                                                                                                                            |
| `start OpenBao: ...`                                                                                                                                                 | Docker Compose could not start OpenBao.                                                                                                                                                                                 |
| `read the state of OpenBao: ...`                                                                                                                                     | The `bao` service did not answer as OpenBao does.                                                                                                                                                                       |
| `OpenBao is empty while this install already used a master key, so its volume was lost, ...`                                                                         | The message points to [Recover the OpenBao of a Compose install](/operate/guides/install/recover-openbao/).                                                                                                             |
| `initialize OpenBao: ...`                                                                                                                                            | OpenBao could not be initialized.                                                                                                                                                                                       |
| `unlock OpenBao: ...: this takes a terminal and the unseal key OpenBao printed when it was set up`                                                                   | OpenBao refused the key, or there is no terminal. While OpenBao is being set up, it ends with `; if you did not save that key, start over with the guide Recover the OpenBao of a Compose install`.                     |
| `renew <variable>: ...`                                                                                                                                              | A token could not be checked, for another reason than a refusal.                                                                                                                                                        |
| `read the root token: ...`                                                                                                                                           | No root token was entered, and more than the backup token needs it.                                                                                                                                                     |
| `find the master key with the root token: OpenBao refused the token`                                                                                                 | The install already used a master key, and the root token is wrong: run the command again and paste the root token, not the unseal key.                                                                                 |
| `find the master key kourou: ...: this OpenBao is not the one that encrypted your builds, ...`                                                                       | [Load a copy](/operate/guides/install/recover-openbao/#load-a-copy-by-hand) of the right OpenBao.                                                                                                                       |
| `create the master key with the root token: ...`                                                                                                                     | OpenBao refused the root token, or could not create the key. Run the command again and paste the root token. If you did not save it, [start over](/operate/guides/install/recover-openbao/#start-over-after-lost-keys). |
| `create <variable> with the root token: ...`                                                                                                                         | OpenBao could not create this token.                                                                                                                                                                                    |
| `have the migration write the policies of the tokens again: ...`                                                                                                     | Postgres refused the change.                                                                                                                                                                                            |
| `stop Kourou before it uses its new tokens: ...`                                                                                                                     | `docker compose stop` failed, and `.env` holds no new token.                                                                                                                                                            |
| `...: Kourou is stopped, rerun this command to finish`                                                                                                               | `.env` could not be written.                                                                                                                                                                                            |
| `create the migration's token with the root token: ...`                                                                                                              | OpenBao refused the root token, or could not write the policy or create the token.                                                                                                                                      |
| `give secrets and storage to the images' user: ...`, or with one of the two names                                                                                    | The folders' owner could not be changed. On storage that refuses it, set `user` on the `api`, `devices` and `admin` services in `compose.override.yaml` to a user who can read and write both folders.                  |
| `the install is started, but its first operator is not registered: ...`                                                                                              | Run the command again, which is safe.                                                                                                                                                                                   |
| `apply the migrations: ...`                                                                                                                                          | The migration failed, for the reason printed above the message.                                                                                                                                                         |
| `start the install: ...`                                                                                                                                             | `docker compose up -d` failed.                                                                                                                                                                                          |
| `<url> does not answer: run docker compose logs <service> in <dir> to see why: ...`                                                                                  | The services API, the devices API or OpenBao did not answer within 2 minutes. A `403` in the logs of `api` or `devices` means OpenBao refuses a token, which `kouadm compose up <dir>` replaces.                        |

`<variable>` is `API_MASTER_KEY_TOKEN`, `DEVICES_MASTER_KEY_TOKEN`, `ADMIN_MASTER_KEY_TOKEN` or `BACKUP_MASTER_KEY_TOKEN`.
Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
