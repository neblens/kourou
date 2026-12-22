---
title: Restore a Compose install
description: Extract an archive from compose backup into a new folder, restore its database and its OpenBao, and start the install.
sidebar:
  order: 7
---

Extracts an archive from [back up a Compose install](/operate/reference/client/compose/back-up-a-compose-install/) into a new folder, gives every file back its owner and mode, creates the database's process roles with the install's own `migrate` service, restores the database and the copy of OpenBao, and starts the install, to [restore it](/operate/guides/install/back-up-and-restore-a-compose-install/).
It runs on a Docker host holding no other install, through `docker compose`, and with `sudo`, since [the images' user](/operate/guides/custom-deployment/get-the-images/#images) owns `secrets` and `storage`.

```sh
kouadm compose restore <dir> <archive|->
```

## Arguments

| Argument    | Required | Description                                                                |
| ----------- | -------- | -------------------------------------------------------------------------- |
| `<dir>`     | yes      | The install's folder to create, which must not exist.                      |
| `<archive>` | yes      | The tar file from `compose backup`, or `-` to read it from standard input. |

## What it does

1. Refuses a host that holds an install's database.
2. Extracts the archive, and refuses one with a copy of OpenBao when the host already holds the volume of that OpenBao, or when there is no terminal to paste the unseal key in.
3. Restores the database.
4. With a copy, loads it into a new OpenBao, restarts it, asks for the original unseal key, then renews the tokens as [`kouadm compose bao renew`](/operate/reference/client/compose/renew-the-openbao-tokens/) does.
5. Starts the install as [`kouadm compose up`](/operate/reference/client/compose/start-a-compose-install/) does, with its prompts, and checks that the services API and the devices API answer.

Pass an archive that holds a copy as a file, not `-`, since the unseal key prompt needs the terminal.
The root token is not needed, unless the tokens have expired or a migration needs it.
An archive without a copy uses the OpenBao already on the host, if the install runs one.

## Example

```sh
sudo kouadm compose restore kourou kourou-<date>.tar
```

For an archive with a copy of OpenBao, once the unseal key is pasted:

```txt
API_MASTER_KEY_TOKEN renewed, valid for 768h0m0s.
DEVICES_MASTER_KEY_TOKEN renewed, valid for 768h0m0s.
BACKUP_MASTER_KEY_TOKEN renewed, valid for 768h0m0s.
Compose project kourou started: the services API and the devices API answer.
Compose project kourou restored and started.
Next:
  kouadm organizations list
```

## Output

The lines above on standard output, without the `renewed` ones for an archive with no copy, the install's folder written to `<dir>`, without `kourou.dump` and `kourou-openbao.snap`, and the install started with the restored database.

## Errors

| Message                                                                                                                                                                                                                     | When                                                                                                                                                                                                 |
| --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `mkdir <dir>: file exists: restore into a new directory`                                                                                                                                                                    | `<dir>` exists. Nothing is changed.                                                                                                                                                                  |
| `this host already holds an install's database, the kourou_postgres volume: ...`                                                                                                                                            | Another install runs on this host, or its database remains. Nothing is changed.                                                                                                                      |
| `this host already holds an OpenBao, the <volume> volume, and the archive would replace it: if no install needs its keys, remove its container, run docker volume rm <volume>, then restore again`                          | The archive holds a copy of OpenBao. `<dir>` is removed, nothing else is changed.                                                                                                                    |
| `the archive holds a copy of OpenBao, and restoring it asks for its unseal key: ...: run this command from a terminal, with the archive as a file`                                                                          | There is no terminal, as with `-`. `<dir>` is removed, nothing else is changed.                                                                                                                      |
| `the archive holds a copy of OpenBao, but its .env and Compose files name no OpenBao to load it into`                                                                                                                       | `<dir>` is removed.                                                                                                                                                                                  |
| `read the Compose project: ...`, `<dir> turns OpenBao on in .env, but Compose leaves it out: ...`                                                                                                                           | The extracted project cannot be read. `<dir>` is removed.                                                                                                                                            |
| `OpenBao in the <service> service already holds keys, so the archive's copy is not loaded and Kourou is not started: if no install needs those keys, run docker compose down -v in <dir>, delete <dir>, then restore again` | The database is restored and `<dir>` stays.                                                                                                                                                          |
| `load the archive's copy of OpenBao: ...: Kourou is not started: to start over, run docker compose down -v in <dir>, delete <dir>, then restore again`                                                                      | The database is restored and `<dir>` stays.                                                                                                                                                          |
| `<dir> restored, but OpenBao is still locked: ...: to finish, <next>`                                                                                                                                                       | The unseal key was wrong.                                                                                                                                                                            |
| `<dir> restored, but Kourou is not started:`, then one line per token, such as `DEVICES_MASTER_KEY_TOKEN expired or was revoked: to replace it, <next>`                                                                     | A token could not be renewed, as with an archive more than 32 days old, when `configure` asks for the original root token.                                                                           |
| `<entry>: outside the project`                                                                                                                                                                                              | An entry's path leaves `<dir>`. `<dir>` is removed.                                                                                                                                                  |
| `<entry>: not a regular file or a directory`                                                                                                                                                                                | The archive holds a link or a device. `<dir>` is removed.                                                                                                                                            |
| `<entry>: ... operation not permitted: run kouadm with sudo, ...`                                                                                                                                                           | This user cannot give a file back to its owner. `<dir>` is removed.                                                                                                                                  |
| `the archive ends before kourou.dump, ...`                                                                                                                                                                                  | The archive is truncated, or not from `compose backup`. `<dir>` is removed.                                                                                                                          |
| `list the host's docker volumes: ...`                                                                                                                                                                                       | Docker does not answer. Nothing is changed.                                                                                                                                                          |
| `create the process roles: ...`, `restore the database: ...`                                                                                                                                                                | The database could not be restored, and `<dir>` stays: [make room on the host](/operate/guides/install/back-up-and-restore-a-compose-install/#make-room-on-the-same-host) and run the command again. |
| `start the install: ...`                                                                                                                                                                                                    | The database is restored but `docker compose up -d` failed: fix the cause and run `kouadm compose up <dir>`.                                                                                         |

`<next>` is `run kouadm compose bao configure <dir>` when OpenBao runs in the `bao` service, and `follow the guide Encrypt a Compose install with OpenBao` when it was [set up by hand](/operate/guides/install/encrypt-a-compose-install-with-openbao/#finish-a-restore).
Starting the install can also fail with the errors of [start a Compose install](/operate/reference/client/compose/start-a-compose-install/#errors).
Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
