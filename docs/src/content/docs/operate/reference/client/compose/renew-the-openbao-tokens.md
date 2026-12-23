---
title: Renew the OpenBao tokens
description: Renew the tokens that use the master key and copy OpenBao, on a Compose install that runs its own OpenBao.
sidebar:
  order: 9
---

Renews `API_MASTER_KEY_TOKEN`, then `DEVICES_MASTER_KEY_TOKEN`, `ADMIN_MASTER_KEY_TOKEN` and `BACKUP_MASTER_KEY_TOKEN`, on a Compose install with [OpenBao in the project](/operate/reference/client/compose/start-a-compose-install/#what-it-does-first).
When one of the four is not set, it renews the others, and its error names [`kouadm compose up`](/operate/reference/client/compose/start-a-compose-install/).
It runs on the Docker host, through `docker compose`, asks nothing and needs no terminal.
You need not schedule it, since [Kourou renews its own tokens](/operate/guides/install/encrypt-a-compose-install-with-openbao/#how-the-tokens-stay-valid) while it runs.
It stays useful when Kourou is stopped for long, or when backups are more than 32 days apart, since only [`compose backup`](/operate/reference/client/compose/back-up-a-compose-install/) and this command renew `BACKUP_MASTER_KEY_TOKEN`.

```sh
kouadm compose bao renew <dir>
```

## Arguments

| Argument | Required | Description                                              |
| -------- | -------- | -------------------------------------------------------- |
| `<dir>`  | yes      | The install's folder, holding `compose.yaml` and `.env`. |

It reads the resolved Compose project, so `.env` and `compose.override.yaml` both count.
OpenBao must be running and unlocked, while Kourou can be stopped.
Kourou needs no restart afterwards.

## Example

```sh
kouadm compose bao renew kourou
```

```txt
API_MASTER_KEY_TOKEN renewed, valid for 768h0m0s.
DEVICES_MASTER_KEY_TOKEN renewed, valid for 768h0m0s.
ADMIN_MASTER_KEY_TOKEN renewed, valid for 768h0m0s.
BACKUP_MASTER_KEY_TOKEN renewed, valid for 768h0m0s.
```

## Output

One line per renewed token on standard output, with the validity OpenBao returned: 768 hours is 32 days.

## Errors

A token that cannot be renewed never keeps the others from being renewed.
Every error exits with status 1, and when OpenBao refuses a renewal, its own error is printed above the message on standard error.

| Message                                              | When                                                       |
| ---------------------------------------------------- | ---------------------------------------------------------- |
| `<dir> runs no OpenBao, so it has no token to renew` | OpenBao is not set up yet, or the key service is external. |

Errors reading the install are those of [start a Compose install](/operate/reference/client/compose/start-a-compose-install/#errors).
Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
