---
title: Set up OpenBao
description: Create the master key and the tokens in the OpenBao of a Compose install, then restart Kourou so it stores new builds encrypted.
sidebar:
  order: 8
---

Sets up the OpenBao of the install's Compose file, the service `bao`, so Kourou stores new builds and subscription secrets encrypted, and starts Kourou.
It runs on the Docker host, through `docker compose`, from a terminal.
It accepts an install without a key service, one made with `kouadm compose init --with-openbao` and one it has already set up.
[Encrypt a Compose install with OpenBao](/operate/guides/install/encrypt-a-compose-install-with-openbao/) walks through it, and encryption needs Kourou v0.2.0-rc.3 or later.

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
   - Creates each missing or refused token, valid for 768 hours: one for each API, and one for [`compose backup`](/operate/reference/client/compose/back-up-a-compose-install/), whose policy `kourou-backup` can only read `sys/storage/raft/snapshot`.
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

| Variable                                             | Value                        |
| ---------------------------------------------------- | ---------------------------- |
| `COMPOSE_PROFILES`                                   | Its profiles, and `openbao`. |
| `API_MASTER_KEY_DRIVER`, `DEVICES_MASTER_KEY_DRIVER` | `transit`                    |
| `API_MASTER_KEY_URL`, `DEVICES_MASTER_KEY_URL`       | `http://bao:8200/v1/transit` |
| `API_MASTER_KEY_NAME`, `DEVICES_MASTER_KEY_NAME`     | `kourou`                     |
| `API_MASTER_KEY_TOKEN`, `DEVICES_MASTER_KEY_TOKEN`   | The tokens it creates.       |
| `BACKUP_MASTER_KEY_TOKEN`                            | The token it creates.        |

The driver, URL and name are written only when `.env` names no key service yet.
Every other line, the file's mode and its owner are kept.

## Run it again

After an interruption, run the same command: it resumes where it stopped, and never creates a second master key.
It does not show the unseal key or the root token again.
When it stops after it has stopped Kourou, Kourou stays stopped until a rerun finishes.

On an install already set up, it renews its tokens and starts Kourou.
On one set up with an earlier release, it also asks for the root token, creates `BACKUP_MASTER_KEY_TOKEN` and restarts Kourou.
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
  schedule kouadm compose bao renew kourou every week, since Kourou's three tokens expire after 32 days
  back up with kouadm compose backup kourou <archive>, which copies OpenBao but not its unseal key: keep that key apart from the archive
```

The prompts, the keys OpenBao prints, the progress of Docker Compose and everything else go to standard error.
For each refused token, standard error also says `<variable> expired or was revoked: this command replaces it.`

## Errors

Every error exits with status 1.

| Message                                                                                                                                                                                                                    | When                                                                                                                                                                                              |
| -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `standard error is not a terminal, where OpenBao shows its keys: run this command from a terminal`                                                                                                                         | Standard error is redirected.                                                                                                                                                                     |
| `find a terminal: ...: run this command from a terminal`                                                                                                                                                                   | Standard input is not a terminal.                                                                                                                                                                 |
| `<dir> is not a Compose install from kouadm compose init`                                                                                                                                                                  | `<dir>` lacks `compose.yaml` or `.env`, or one is not a regular file.                                                                                                                             |
| `read the Compose project: ...`                                                                                                                                                                                            | Docker Compose cannot read the project, or it holds no service.                                                                                                                                   |
| `<dir> has a Compose file without OpenBao: run kouadm compose update <dir> first`                                                                                                                                          | The Compose file is from an older release.                                                                                                                                                        |
| `<dir> already uses a key service outside the project: follow the guide Encrypt builds and subscription secrets at rest`                                                                                                   | The key service is not part of the Compose project.                                                                                                                                               |
| `<dir> already runs its own OpenBao in the <service> service, which this command leaves alone: follow the guide Encrypt a Compose install with OpenBao`                                                                    | OpenBao was [set up by hand](/operate/guides/install/encrypt-a-compose-install-with-openbao/#if-you-set-openbao-up-by-hand).                                                                      |
| `<dir> gives the services API and the devices API different master keys: set each DEVICES_MASTER_KEY_DRIVER, _URL and _NAME to its API_MASTER_KEY_ value`                                                                  | The two APIs do not name the same key service, address and key.                                                                                                                                   |
| `check the install's release can encrypt: ...: update the install with kouadm compose update first`                                                                                                                        | The install runs a release older than v0.2.0-rc.3, or Postgres did not start, for the reason printed above the message.                                                                           |
| `<dir> turns OpenBao on in .env, but Compose leaves it out: remove COMPOSE_PROFILES from your shell, or run kouadm compose update <dir> if its Compose file has no bao service`                                            | Your shell sets `COMPOSE_PROFILES` without `openbao`, which overrides `.env`.                                                                                                                     |
| `find whether the database already uses a master key: ...`                                                                                                                                                                 | Postgres refused the question, for the reason printed above the message.                                                                                                                          |
| `<dir>/.env is owned by <uid>:<gid>, which this user cannot keep, ...`                                                                                                                                                     | `.env` belongs to another user: run the command as that user or with `sudo`.                                                                                                                      |
| `start OpenBao: ...`                                                                                                                                                                                                       | Docker Compose could not start Postgres and OpenBao.                                                                                                                                              |
| `<url> does not answer: run docker compose logs <service> in <dir> to see why: ...`                                                                                                                                        | The services API, the devices API or OpenBao did not answer within 2 minutes.                                                                                                                     |
| `read the state of OpenBao: ...`                                                                                                                                                                                           | OpenBao's answer cannot be read.                                                                                                                                                                  |
| `OpenBao is empty while this install already used a master key, so its volume was lost, and a new master key would open nothing stored before: restore its snapshot with the guide Encrypt a Compose install with OpenBao` | OpenBao's volume was lost, even if the tokens are no longer in `.env`.                                                                                                                            |
| `initialize OpenBao: ...`                                                                                                                                                                                                  | OpenBao could not be initialized.                                                                                                                                                                 |
| `unlock OpenBao: ...: this takes a terminal and the unseal key OpenBao printed when it was set up`                                                                                                                         | OpenBao refused the key. On an install that never used a master key, the message goes on with `; if you did not save that key, start over with the guide Encrypt a Compose install with OpenBao`. |
| `renew <variable>: ...`                                                                                                                                                                                                    | A token could not be checked, for another reason than a refusal.                                                                                                                                  |
| `hide what you type: ...: run this command from a terminal`                                                                                                                                                                | A root token is needed and the terminal cannot hide it.                                                                                                                                           |
| `read the root token: ...`                                                                                                                                                                                                 | No root token was entered.                                                                                                                                                                        |
| `find the master key with the root token: OpenBao refused the token`                                                                                                                                                       | The install already used a master key, and the root token is wrong.                                                                                                                               |
| `find the master key kourou: ...: this OpenBao is not the one that encrypted your builds, so restore its snapshot with the guide Encrypt a Compose install with OpenBao`                                                   | The install already used a master key, and OpenBao does not hold it.                                                                                                                              |
| `create the master key with the root token: ...`                                                                                                                                                                           | OpenBao refused the root token, or could not create the key.                                                                                                                                      |
| `create <variable> with the root token: ...`                                                                                                                                                                               | OpenBao could not create this token.                                                                                                                                                              |
| `stop Kourou before it starts encrypting: ...`                                                                                                                                                                             | `docker compose stop` failed, and `.env` holds no new setting.                                                                                                                                    |
| `...: Kourou is stopped, rerun this command to finish`                                                                                                                                                                     | `.env` could not be written.                                                                                                                                                                      |
| `<dir> does not use the settings written to .env, so Kourou is not started: remove the MASTER_KEY variables from your shell and from compose.override.yaml, then rerun this command`                                       | Your shell or `compose.override.yaml` overrides `.env`.                                                                                                                                           |
| `create the migration's token with the root token: ...`                                                                                                                                                                    | OpenBao refused the root token, or could not write the policy or create the token.                                                                                                                |
| `apply the migrations: ...`                                                                                                                                                                                                | The migration failed, for the reason printed above the message.                                                                                                                                   |
| `start the install: ...`                                                                                                                                                                                                   | `docker compose up -d` failed.                                                                                                                                                                    |

`<variable>` is `API_MASTER_KEY_TOKEN`, `DEVICES_MASTER_KEY_TOKEN` or `BACKUP_MASTER_KEY_TOKEN`.
What to do is in [If something goes wrong](/operate/guides/install/encrypt-a-compose-install-with-openbao/#if-something-goes-wrong).

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
