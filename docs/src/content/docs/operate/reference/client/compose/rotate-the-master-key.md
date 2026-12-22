---
title: Rotate the master key
description: Rotate the master key of a Compose install that runs its own OpenBao, and rewrap what Kourou stores, while Kourou keeps running.
sidebar:
  order: 10
---

Rotates the master key and rewraps what Kourou stores, on a Compose install with [OpenBao in the project](/operate/reference/client/compose/start-a-compose-install/#with-openbao-in-the-project), whether it was set up with [`kouadm compose bao configure`](/operate/reference/client/compose/set-up-openbao/) or [by hand](/operate/guides/install/encrypt-a-compose-install-with-openbao/#if-you-set-openbao-up-by-hand).
Kourou keeps running, no build file is read or rewritten, and existing builds download identical.
It runs on the Docker host, through `docker compose`, from a terminal, and needs the OpenBao root token, so you cannot schedule it.
[Encrypt a Compose install with OpenBao](/operate/guides/install/encrypt-a-compose-install-with-openbao/#rotate-the-master-key) walks through it.

```sh
kouadm compose bao rotate <dir>
```

## Arguments

| Argument | Required | Description                                              |
| -------- | -------- | -------------------------------------------------------- |
| `<dir>`  | yes      | The install's folder, holding `compose.yaml` and `.env`. |

It reads the resolved Compose project, so `.env` and `compose.override.yaml` both count.
It needs no `BACKUP_MASTER_KEY_TOKEN`.

## What it does

1. Checks that the project runs its own OpenBao.
2. Starts Postgres and OpenBao if they are stopped, and unlocks OpenBao when it is locked.
3. Asks for the root token, and creates with it a token valid for 1 hour, which carries the `<key>-rewrap` policy, where `<key>` is the master key's name, such as `kourou`.
4. Copies OpenBao to `<dir>/kourou-openbao.snap`.
5. Rotates the master key.
6. Copies OpenBao again, replacing the first copy.
7. Rewraps every stored build data key and subscription secret with the new key version, through the `migrate` service.

Running it again after a failure or an interruption is safe: it adds one more key version, and OpenBao keeps the old ones.
It never retires old versions.

## The copy of OpenBao

The command leaves one file in the install's folder, `kourou-openbao.snap`, with mode `0600`, which each new copy replaces.
It opens only with your unseal key.
It sits on the same host as OpenBao, so it covers a lost volume, not a lost host: run [`kouadm compose backup`](/operate/reference/client/compose/back-up-a-compose-install/) right after.
`compose backup` never archives this file, and adds its own fresh copy instead.

A copy of OpenBao taken before the rotation, such as the one in an older archive, opens nothing stored after it.
An older archive still restores as a whole, since its database and its copy date from the same time.

## Prompts

Nothing shows as you paste.

| Prompt                                                                                            | When               |
| ------------------------------------------------------------------------------------------------- | ------------------ |
| `OpenBao is locked: paste its unseal key, nothing shows as you paste.`, then OpenBao's own prompt | OpenBao is locked. |
| `Paste the OpenBao root token, nothing shows as you paste: `                                      | Every run.         |

## Example

```sh
kouadm compose bao rotate kourou
```

```txt
rewrapped: 12 build keys, 3 subscription secrets
The master key of kourou is rotated, and kourou/kourou-openbao.snap holds a copy of OpenBao that opens everything stored.
Next:
  back up now with kouadm compose backup kourou <archive>, since a copy of OpenBao taken earlier opens nothing stored from now on
```

## Output

On standard output, how many build data keys and subscription secrets were rewrapped, then the confirmation and the backup to take.
The prompts, the progress of Docker Compose and errors go to standard error.

## Errors

Every error exits with status 1.

| Message                                                                                                                                                                         | When                                                                                                                        |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------- |
| `<dir> is not a Compose install from kouadm compose init`                                                                                                                       | `<dir>` lacks `compose.yaml` or `.env`, or one is not a regular file.                                                       |
| `read the Compose project: ...`                                                                                                                                                 | Docker Compose cannot read the project, or it holds no service.                                                             |
| `<dir> turns OpenBao on in .env, but Compose leaves it out: remove COMPOSE_PROFILES from your shell, or run kouadm compose update <dir> if its Compose file has no bao service` | Your shell sets `COMPOSE_PROFILES` without `openbao`, which overrides `.env`.                                               |
| `<dir> runs no OpenBao, so it has no master key to rotate`                                                                                                                      | Encryption is off, or the key service is outside the Compose project.                                                       |
| `start OpenBao: ...`                                                                                                                                                            | Docker Compose could not start Postgres and OpenBao.                                                                        |
| `<url> does not answer: run docker compose logs <service> in <dir> to see why: ...`                                                                                             | OpenBao did not answer within 2 minutes.                                                                                    |
| `read the state of OpenBao: ...`                                                                                                                                                | OpenBao's answer cannot be read.                                                                                            |
| `OpenBao in the <service> service is not initialized: <next>`                                                                                                                   | OpenBao is empty.                                                                                                           |
| `unlock OpenBao: ...: this takes a terminal and the unseal key OpenBao printed when it was set up`                                                                              | OpenBao refused the key, or there is no terminal.                                                                           |
| `read the root token: ...`                                                                                                                                                      | No root token was entered, or there is no terminal to hide it.                                                              |
| `create the rewrap's token with the root token: ...`                                                                                                                            | OpenBao refused the root token, does not hold the `<key>-rewrap` policy, or could not create the token. Nothing is changed. |
| `...: the master key is not rotated`                                                                                                                                            | The first copy of OpenBao failed.                                                                                           |
| `rotate the master key: ...: it may be rotated already, and then <dir>/kourou-openbao.snap opens nothing stored from now on: rerun this command`                                | OpenBao did not confirm the rotation, so the key may be rotated or not.                                                     |
| `...: the master key is rotated, but <dir>/kourou-openbao.snap opens nothing stored from now on: rerun this command`                                                            | The second copy of OpenBao failed, so nothing is rewrapped.                                                                 |
| `rewrap what Kourou stores: ...: the master key is rotated and OpenBao keeps its old versions: fix what is printed above, then rerun this command`                              | The rewrap failed, for the reason printed above the message.                                                                |

`<next>` is `run kouadm compose bao configure <dir>` when OpenBao runs in the `bao` service, and `follow the guide Encrypt a Compose install with OpenBao` when it was set up by hand.

When the output above the rewrap error says `these values stay on their old key version, since the key service cannot read them, so delete each: ...`, delete each build or subscription it names: running the command again does not fix it.
Every other value is rewrapped, so back up once you have deleted them.

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
