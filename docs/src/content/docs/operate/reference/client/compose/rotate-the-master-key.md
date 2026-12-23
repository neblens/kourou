---
title: Rotate the master key
description: Rotate the master key of a Compose install that runs its own OpenBao, and rewrap what Kourou stores, while Kourou keeps running.
sidebar:
  order: 10
---

Rotates the master key and rewraps what Kourou stores, on a Compose install with [OpenBao in the project](/operate/reference/client/compose/start-a-compose-install/#with-openbao-in-the-project).
Kourou keeps running, no build file is read or rewritten, and existing builds download identical.
It runs on the Docker host, through `docker compose`, from a terminal, and needs the OpenBao root token, so you cannot schedule it.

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

1. Checks that the project runs its own OpenBao, with the master key `kouadm compose bao configure` created, and changes nothing otherwise.
2. Starts Postgres and OpenBao if they are stopped, and unlocks OpenBao when it is locked.
3. Asks for the root token, and creates with it a token valid for 1 hour and not renewable past it, which carries the `kourou-rewrap` policy.
4. Copies OpenBao to `<dir>/kourou-openbao.snap`.
5. Rotates the master key.
6. Copies OpenBao again, replacing the first copy.
7. Rewraps every stored build data key, subscription secret and storage location key pair with the new key version, through the `migrate` service.

Running it again after a failure or an interruption is safe: it adds one more key version, and OpenBao keeps the old ones.
It never retires old versions: to do it yourself, see [retire old versions](/operate/guides/custom-deployment/encrypt-builds-at-rest/#retire-old-versions).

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
rewrapped: 12 build keys, 3 subscription secrets, 4 storage location key pairs
The master key of kourou is rotated, and kourou/kourou-openbao.snap holds a copy of OpenBao that opens everything stored.
Next:
  back up now with kouadm compose backup kourou <archive>, since a copy of OpenBao taken earlier opens nothing stored from now on
```

## Output

On standard output, how many build data keys, subscription secrets and storage location key pairs, two per location, were rewrapped, then the confirmation and the backup to take.
The prompts, the progress of Docker Compose and errors go to standard error.

## Errors

Every error exits with status 1.

| Message                                                                                                                                            | When                                                                                                                                                                                                  |
| -------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `<dir> runs no OpenBao, so it has no master key to rotate`                                                                                         | Encryption is off, or the key service is external: [rotate its key yourself](/operate/guides/custom-deployment/encrypt-builds-at-rest/#rotate-the-master-key).                                        |
| `create the rewrap's token with the root token: ...`                                                                                               | OpenBao refused the root token, does not hold the `kourou-rewrap` policy, or could not create the token. Nothing is changed. For `No policy named`, run `kouadm compose up <dir>`, then rotate again. |
| `...: the master key is not rotated`                                                                                                               | The first copy of OpenBao failed: fix what is printed above the message, then run the command again.                                                                                                  |
| `rotate the master key: ...: it may be rotated already, and then <dir>/kourou-openbao.snap opens nothing stored from now on: rerun this command`   | OpenBao did not confirm the rotation, so the key may be rotated or not.                                                                                                                               |
| `...: the master key is rotated, but <dir>/kourou-openbao.snap opens nothing stored from now on: rerun this command`                               | The second copy of OpenBao failed, so nothing is rewrapped.                                                                                                                                           |
| `rewrap what Kourou stores: ...: the master key is rotated and OpenBao keeps its old versions: fix what is printed above, then rerun this command` | The rewrap failed, for the reason printed above the message.                                                                                                                                          |

When the output above the rewrap error says `migrations are pending: ...`, the install was updated but not started since: run [`kouadm compose up`](/operate/reference/client/compose/start-a-compose-install/), then rotate again.

When the output above the rewrap error says `these values stay on their old key version, since the key service cannot read them, so delete each, or replace a storage location's with kouadm locations set-credentials: ...`, delete each build or subscription it names, and [replace the key pair](/operate/reference/client/locations/set-storage-location-credentials/) of each storage location it names: running the command again does not fix it.
Every other value is rewrapped, so back up once you have deleted them.

Errors reading the install, unlocking OpenBao and reading the root token are those of [start a Compose install](/operate/reference/client/compose/start-a-compose-install/#errors).
Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
