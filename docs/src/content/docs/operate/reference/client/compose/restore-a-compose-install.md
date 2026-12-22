---
title: Restore a Compose install
description: Extract an archive from compose backup into a new folder, restore its database, and start the install.
sidebar:
  order: 7
---

Extracts an archive from [back up a Compose install](/operate/reference/client/compose/back-up-a-compose-install/) into a new folder, gives every file back its owner and mode, creates the database's process roles with the install's own `migrate` service, restores the database, and starts the install, to [restore it](/operate/guides/install/back-up-and-restore-a-compose-install/).
It runs on a Docker host holding no other install, through `docker compose`, and with `sudo`, since [the images' user](/operate/guides/custom-deployment/get-the-images/#images) owns `secrets` and `storage`.

```sh
kouadm compose restore <dir> <archive|->
```

## Arguments

| Argument    | Required | Description                                                                |
| ----------- | -------- | -------------------------------------------------------------------------- |
| `<dir>`     | yes      | The install's folder to create, which must not exist.                      |
| `<archive>` | yes      | The tar file from `compose backup`, or `-` to read it from standard input. |

## Example

```sh
sudo kouadm compose restore kourou kourou-<date>.tar
```

```txt
Compose project kourou restored and started.
Next:
  kouadm organizations list
```

## Output

The next steps on standard output, the install's folder written to `<dir>`, without `kourou.dump`, and the install started with the restored database.

## Errors

| Message                                                                          | When                                                                                                                                                                                                 |
| -------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `mkdir <dir>: file exists: restore into a new directory`                         | `<dir>` exists. Nothing is changed.                                                                                                                                                                  |
| `this host already holds an install's database, the kourou_postgres volume: ...` | Another install runs on this host, or its database remains. Nothing is changed.                                                                                                                      |
| `<entry>: outside the project`                                                   | An entry's path leaves `<dir>`. `<dir>` is removed.                                                                                                                                                  |
| `<entry>: not a regular file or a directory`                                     | The archive holds a link or a device. `<dir>` is removed.                                                                                                                                            |
| `<entry>: ... operation not permitted: run kouadm with sudo, ...`                | This user cannot give a file back to its owner. `<dir>` is removed.                                                                                                                                  |
| `the archive ends before kourou.dump, ...`                                       | The archive is truncated, or not from `compose backup`. `<dir>` is removed.                                                                                                                          |
| `list the host's docker volumes: ...`                                            | Docker does not answer. Nothing is changed.                                                                                                                                                          |
| `create the process roles: ...`, `restore the database: ...`                     | The database could not be restored, and `<dir>` stays: [make room on the host](/operate/guides/install/back-up-and-restore-a-compose-install/#make-room-on-the-same-host) and run the command again. |
| `start the install: ...`                                                         | The database is restored but `docker compose up -d` failed: fix the cause and run it in `<dir>`.                                                                                                     |

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
