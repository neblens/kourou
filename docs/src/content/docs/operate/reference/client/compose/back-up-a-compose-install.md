---
title: Back up a Compose install
description: Archive a Compose install's database and folder into one tar file, with the services API stopped meanwhile.
sidebar:
  order: 4
---

Checks that the release of an install made by [create a Compose install](/operate/reference/client/compose/create-a-compose-install/) can restore its process roles, stops its services API, saves its database, archives the dump with every file of the install's folder, then starts the services API again, to [back it up](/operate/guides/install/back-up-and-restore-a-compose-install/).
It runs on the Docker host, through `docker compose`, and with `sudo`, since [the images' user](/operate/guides/custom-deployment/get-the-images/#images) owns `secrets` and `storage`.

```sh
kouadm compose backup <dir> <archive|->
```

## Arguments

| Argument    | Required | Description                                                                                  |
| ----------- | -------- | -------------------------------------------------------------------------------------------- |
| `<dir>`     | yes      | The install's folder, holding `compose.yaml` and `.env`.                                     |
| `<archive>` | yes      | The tar file to write, which must not exist, or `-` to write the archive to standard output. |

## Example

```sh
sudo kouadm compose backup kourou - | ssh <backup_host> 'cat > kourou-<date>.tar'
```

- `<backup_host>` is the machine that keeps your archives.
- `<date>` tells your archives apart, such as `2026-12-14`.

## Output

A tar archive, uncompressed, holding:

| Entry         | Content                                                                                     |
| ------------- | ------------------------------------------------------------------------------------------- |
| Every other   | The install's folder, `secrets` and `storage` included, with each file's owner and mode.    |
| `kourou.dump` | The database, in the `pg_dump` custom format, always last, so a truncated archive lacks it. |

A file written to `<archive>` gets mode `0600`.
The archive itself is left out when written inside the folder.

## Errors

| Message                                                   | When                                                                                                                                            |
| --------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------- |
| `<dir> is not a Compose install from kouadm compose init` | `<dir>` lacks `compose.yaml` or `.env`, or one is not a regular file.                                                                           |
| `check the install's release restores its roles: ...`     | The install's release has no `admin migrate roles`: [upgrade it](/operate/guides/install/upgrade-a-compose-install/) first. Nothing is stopped. |
| `stop the services API: ...`                              | `docker compose stop api` failed. The services API is started again.                                                                            |
| `archive <path>: not a regular file or a directory, ...`  | The folder holds a link or a device: move what it points to into the folder. The services API is started again.                                 |
| `dump the database: ...`                                  | `pg_dump` failed, for instance with Postgres stopped. The services API is started again.                                                        |
| `... permission denied: run kouadm with sudo, ...`        | A file of the folder is unreadable to this user. The services API is started again.                                                             |
| `start the services API again: ...`                       | `docker compose start api` failed after the backup, which is kept: start it yourself.                                                           |

A file written to `<archive>` is removed when archiving fails.
Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
