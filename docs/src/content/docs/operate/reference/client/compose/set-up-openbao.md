---
title: Set up OpenBao
description: Create the master key and the tokens in the OpenBao of a Compose install, then restart Kourou so it stores new builds encrypted.
sidebar:
  order: 8
---

Sets up the OpenBao of the install's Compose file, the service `bao`, so Kourou stores new builds, subscription secrets and storage location key pairs encrypted, encrypts the secrets and key pairs stored before, and starts Kourou.
It runs on the Docker host, through `docker compose`, from a terminal, without redirecting its standard error.
It accepts an install without a key service and one it has already set up, and refuses any external key service, even one in the same Compose project, or another master key in the same OpenBao.
[Encrypt a Compose install with OpenBao](/operate/guides/install/encrypt-a-compose-install-with-openbao/#set-up-openbao) walks through it, and encryption needs Kourou v0.2.0-rc.3 or later.
For a lost volume or lost keys, see [Recover the OpenBao of a Compose install](/operate/guides/install/recover-openbao/).

```sh
kouadm compose bao configure <dir>
```

## Arguments

| Argument | Required | Description                                              |
| -------- | -------- | -------------------------------------------------------- |
| `<dir>`  | yes      | The install's folder, holding `compose.yaml` and `.env`. |

It reads the resolved Compose project, so `.env` and `compose.override.yaml` both count.

## What it does

1. Checks that it runs from a terminal, that the install is one it accepts and that its release can encrypt, which starts Postgres, and changes nothing otherwise.
2. Adds `openbao` to `COMPOSE_PROFILES` in `.env`, keeping the profiles already there.
3. Reads in `.env` and in the database whether the install already used a master key, then starts OpenBao.
4. Initializes an empty OpenBao with one unseal key, unless the install already used a master key, and OpenBao prints that key and the root token on standard error.
5. Unlocks OpenBao when it is locked.
6. Renews each token that `.env` holds.
7. When a token is missing or refused, asks for the root token, then:
   - On an install that never used a master key, turns on the `transit` engine if needed and creates the master key `kourou`.
   - On any other install, checks that the master key exists, and never creates one.
   - Creates each missing or refused token, valid for 768 hours: one for each API, one for the admin process, whose policy `kourou-admin` can read the key and encrypt, never decrypt, and one for [`compose backup`](/operate/reference/client/compose/back-up-a-compose-install/), whose policy `kourou-backup` can only read `sys/storage/raft/snapshot`.
   - On an install that already used a master key, has the migration of step 9 write the policies of the other tokens again, since a copy of OpenBao taken before an upgrade lacks the newer ones.
8. When `.env` needs a new setting or token, stops the services API, the devices API and the admin process, then writes to `.env`.
9. Starts the install as [`kouadm compose up`](/operate/reference/client/compose/start-a-compose-install/) does, and checks that the services API and the devices API answer.

## Prompts

Nothing shows as you paste.

| Prompt                                                                                                         | When                                                                       |
| -------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------- |
| `OpenBao is locked: paste its unseal key, nothing shows as you paste.`, then OpenBao's own prompt              | OpenBao is locked, as right after it is initialized.                       |
| `Paste the OpenBao root token, nothing shows as you paste: `                                                   | A token is missing or refused.                                             |
| `The migration needs new rights on the master key: paste the OpenBao root token, nothing shows as you paste: ` | The migration needs the root token, and this run has not asked for it yet. |

The unseal key goes straight to OpenBao, and `kouadm` writes neither the unseal key nor the root token anywhere.

## What it writes to `.env`

| Variable                                                                        | Value                        |
| ------------------------------------------------------------------------------- | ---------------------------- |
| `COMPOSE_PROFILES`                                                              | Its profiles, and `openbao`. |
| `API_MASTER_KEY_DRIVER`, `DEVICES_MASTER_KEY_DRIVER`, `ADMIN_MASTER_KEY_DRIVER` | `transit`                    |
| `API_MASTER_KEY_URL`, `DEVICES_MASTER_KEY_URL`, `ADMIN_MASTER_KEY_URL`          | `http://bao:8200/v1/transit` |
| `API_MASTER_KEY_NAME`, `DEVICES_MASTER_KEY_NAME`, `ADMIN_MASTER_KEY_NAME`       | `kourou`                     |
| `API_MASTER_KEY_TOKEN`, `DEVICES_MASTER_KEY_TOKEN`, `ADMIN_MASTER_KEY_TOKEN`    | The tokens it creates.       |
| `BACKUP_MASTER_KEY_TOKEN`                                                       | The token it creates.        |

The driver, URL and name are written only when `.env` names no key service yet, and on an install set up before the admin process used the master key, only the `ADMIN_MASTER_KEY_*` lines it lacks are added.
Every other line, the file's mode and its owner are kept.

## Run it again

After an interruption, run the same command: it resumes where it stopped, and never creates a second master key.
It does not show the unseal key or the root token again.
When it stops after it has stopped Kourou, Kourou stays stopped until a rerun finishes.

On an install already set up, it renews its tokens and starts Kourou.
It asks only for what it needs: the unseal key when OpenBao is locked, and the root token to replace a refused token or for a migration that needs it.

## Example

```sh
kouadm compose bao configure kourou
```

## Output

Once both APIs answer, on standard output:

```txt
Compose project kourou started: the services API and the devices API answer.
OpenBao is set up: Kourou stores every new build encrypted.
Next:
  schedule kouadm compose bao renew kourou every week, since Kourou's four tokens expire after 32 days
  back up with kouadm compose backup kourou <archive>, which copies OpenBao but not its unseal key: keep that key apart from the archive
```

The prompts, the keys OpenBao prints, the progress of Docker Compose and everything else go to standard error.
For each refused token, standard error also says `<variable> expired or was revoked: this command replaces it.`

## Errors

Every error exits with status 1.

| Message                                                                                                                                                                              | When                                                                                                                                                                                                                                                                          |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `check the install's release can encrypt: ...: update the install with kouadm compose update first`                                                                                  | The install runs a release older than v0.2.0-rc.3, or Postgres did not start, for the reason printed above the message.                                                                                                                                                       |
| `<dir> has a Compose file from an older release: run kouadm compose update <dir> first`                                                                                              | The Compose file has no `bao` service, or gives the admin process no master key. Nothing is changed.                                                                                                                                                                          |
| `find whether the database already uses a master key: ...`                                                                                                                           | Postgres refused the question, for the reason printed above the message.                                                                                                                                                                                                      |
| `<dir>/.env is owned by <uid>:<gid>, which this user cannot keep, ...`                                                                                                               | `.env` belongs to another user: run the command as that user or with `sudo`.                                                                                                                                                                                                  |
| `initialize OpenBao: ...`                                                                                                                                                            | OpenBao could not be initialized.                                                                                                                                                                                                                                             |
| `renew <variable>: ...`                                                                                                                                                              | A token could not be checked, for another reason than a refusal.                                                                                                                                                                                                              |
| `find the master key with the root token: OpenBao refused the token`                                                                                                                 | The install already used a master key, and the root token is wrong: run the command again and paste the root token, not the unseal key.                                                                                                                                       |
| `create the master key with the root token: ...`                                                                                                                                     | OpenBao refused the root token, or could not create the key. Run the command again and paste the root token. If you did not save it, [start over](/operate/guides/install/recover-openbao/#start-over-after-lost-keys), only for this message since nothing is encrypted yet. |
| `create <variable> with the root token: ...`                                                                                                                                         | OpenBao could not create this token.                                                                                                                                                                                                                                          |
| `stop Kourou before it starts encrypting: ...`                                                                                                                                       | `docker compose stop` failed, and `.env` holds no new setting.                                                                                                                                                                                                                |
| `...: Kourou is stopped, rerun this command to finish`                                                                                                                               | `.env` could not be written.                                                                                                                                                                                                                                                  |
| `<dir> does not use the settings written to .env, so Kourou is not started: remove the MASTER_KEY variables from your shell and from compose.override.yaml, then rerun this command` | Your shell or `compose.override.yaml` overrides `.env`.                                                                                                                                                                                                                       |

`<variable>` is `API_MASTER_KEY_TOKEN`, `DEVICES_MASTER_KEY_TOKEN`, `ADMIN_MASTER_KEY_TOKEN` or `BACKUP_MASTER_KEY_TOKEN`.

Errors reading the install, reaching and unlocking OpenBao, migrating and starting Kourou are those of [start a Compose install](/operate/reference/client/compose/start-a-compose-install/#errors).
Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
