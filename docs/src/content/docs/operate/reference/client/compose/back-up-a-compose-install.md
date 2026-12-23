---
title: Back up a Compose install
description: Archive a Compose install's database and folder into one tar file, with the services API stopped meanwhile unless the builds sit in a bucket.
sidebar:
  order: 6
---

Checks that the release of an install made by [create a Compose install](/operate/reference/client/compose/create-a-compose-install/) can restore its process roles, saves its database and archives the dump with every file of the install's folder, to [back it up](/operate/guides/install/back-up-and-restore-a-compose-install/).
It runs on the Docker host, through `docker compose`, and with `sudo`, since [the images' user](/operate/guides/custom-deployment/get-the-images/#images) owns `secrets` and `storage`.

It reads `STORAGE_DRIVER` from the install's `.env`.
With `fs`, the default, it stops the services API meanwhile and starts it again after, once you confirm.
With `s3`, it leaves the services API running and the bucket's files out of the archive.
With either, the database dump holds the declared [storage locations](/operate/guides/storage-locations/declare-a-storage-location/) and which organization uses which one, and the archive never holds the files of their buckets: back those up separately.

With the [bundled OpenBao](/operate/reference/client/compose/start-a-compose-install/#what-it-does-first), it renews `BACKUP_MASTER_KEY_TOKEN` and checks that it can copy OpenBao before it stops anything, then adds a copy taken after the database dump.
It needs no terminal, unseal key or root token, and the archive never holds the unseal key.
[Setting OpenBao up](/operate/reference/client/compose/start-a-compose-install/#setting-openbao-up) creates the token.
It copies only the bundled OpenBao: with your own key service, even another OpenBao in the same Compose project, it needs no `BACKUP_MASTER_KEY_TOKEN` and the archive holds no copy, so back that key service up on its own.
Between an [update](/operate/reference/client/compose/update-a-compose-install/) from v0.1 and the first `up`, it refuses, since `BACKUP_MASTER_KEY_TOKEN` is not set.

On a v0.1 Compose file, it prints `This install has no key service yet, so the archive holds its builds and subscription secrets in plaintext: keep it private.` on standard error.

```sh
kouadm compose backup <dir> <archive|-> [--yes]
```

## Arguments

| Argument    | Required | Description                                                                                  |
| ----------- | -------- | -------------------------------------------------------------------------------------------- |
| `<dir>`     | yes      | The install's folder, holding `compose.yaml` and `.env`.                                     |
| `<archive>` | yes      | The tar file to write, which must not exist, or `-` to write the archive to standard output. |
| `--yes`     | no       | Stop the services API without asking, for a scheduled backup. Ignored with `s3`.             |

With `fs`, before it stops the services API, it prints `The services API stops while the backup runs, so clients get no answer from it. Continue? [y/N] ` to standard error and reads an answer from standard input.
`y` or `yes` in any case goes on, and any other answer, or none, as in a cron job without a terminal, fails with `backup canceled: pass --yes to back up with the services API stopped`, runs nothing and writes no archive.

## Example

```sh
sudo kouadm compose backup kourou - | ssh <backup_host> 'umask 077 && cat > kourou-<date>.tar'
```

- `<backup_host>` is the machine that keeps your archives.
- `<date>` tells your archives apart, such as `2026-12-14`.

`umask 077` makes the archive readable by your account only on the backup host, since it holds `.env`, the link signing key and the database.

## Output

A tar archive, uncompressed, holding:

| Entry                 | Content                                                                                     |
| --------------------- | ------------------------------------------------------------------------------------------- |
| Every other           | The install's folder, `secrets` and `storage` included, with each file's owner and mode.    |
| `kourou-openbao.snap` | The copy of OpenBao, only with the bundled one, just before `kourou.dump`.                  |
| `kourou.dump`         | The database, in the `pg_dump` custom format, always last, so a truncated archive lacks it. |

A file written to `<archive>` gets mode `0600`.
The archive itself is left out when written inside the folder, and so is the `kourou-openbao.snap` that [`kouadm compose bao rotate`](/operate/reference/client/compose/rotate-the-master-key/) leaves there.

## Errors

| Message                                                                                                                                | When                                                                                                                                                                                                                             |
| -------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `backup canceled: pass --yes to back up with the services API stopped`                                                                 | The answer was not `y` or `yes`, or there was none. Nothing is stopped.                                                                                                                                                          |
| `check the install's release restores its roles: ...`                                                                                  | The install's release has no `admin migrate roles`: [upgrade it](/operate/guides/install/upgrade-a-compose-install/) first. Nothing is stopped.                                                                                  |
| `BACKUP_MASTER_KEY_TOKEN is not set: ...`, `BACKUP_MASTER_KEY_TOKEN expired or was revoked: ...`, `renew BACKUP_MASTER_KEY_TOKEN: ...` | The token could not be renewed, and the message says what to do. Nothing is stopped.                                                                                                                                             |
| `copy OpenBao: ...`                                                                                                                    | OpenBao could not be copied. Nothing is stopped, or the services API is started again. For `permission denied`, the token's policy is missing: delete `BACKUP_MASTER_KEY_TOKEN` from `.env`, then run `kouadm compose up <dir>`. |
| `stop the services API: ...`                                                                                                           | `docker compose stop api` failed. The services API is started again.                                                                                                                                                             |
| `archive <path>: not a regular file or a directory, ...`                                                                               | The folder holds a link or a device: move what it points to into the folder. The services API is started again.                                                                                                                  |
| `dump the database: ...`                                                                                                               | `pg_dump` failed, for instance with Postgres stopped. The services API is started again.                                                                                                                                         |
| `... permission denied: run kouadm with sudo, ...`                                                                                     | A file of the folder is unreadable to this user. The services API is started again.                                                                                                                                              |
| `start the services API again: ...`                                                                                                    | `docker compose start api` failed after the backup, which is kept: start it yourself.                                                                                                                                            |

A file written to `<archive>` is removed when archiving fails.
Errors reading the install are those of [start a Compose install](/operate/reference/client/compose/start-a-compose-install/#errors), and stop nothing.
Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
