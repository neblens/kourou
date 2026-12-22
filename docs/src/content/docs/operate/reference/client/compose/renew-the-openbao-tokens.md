---
title: Renew the OpenBao tokens
description: Renew the tokens that use the master key and copy OpenBao, on a Compose install that runs its own OpenBao.
sidebar:
  order: 9
---

Renews `API_MASTER_KEY_TOKEN`, then `DEVICES_MASTER_KEY_TOKEN`, then `BACKUP_MASTER_KEY_TOKEN`, which it skips without a message when it is not set, on a Compose install with [OpenBao in the project](/operate/reference/client/compose/start-a-compose-install/#with-openbao-in-the-project), whether it was set up with [`kouadm compose bao configure`](/operate/reference/client/compose/set-up-openbao/) or [by hand](/operate/guides/install/encrypt-a-compose-install-with-openbao/#if-you-set-openbao-up-by-hand).
It runs on the Docker host, through `docker compose`, asks nothing and needs no terminal, so a [weekly scheduled task](/operate/guides/install/encrypt-a-compose-install-with-openbao/#renew-the-tokens-every-week) can run it.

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
BACKUP_MASTER_KEY_TOKEN renewed, valid for 768h0m0s.
```

## Output

One line per renewed token on standard output, with the validity OpenBao returned: 768 hours is 32 days.

## Errors

A token that cannot be renewed never keeps the others from being renewed.
Every error exits with status 1, and when OpenBao refuses a renewal, its own error is printed above the message on standard error.

| Message                                                                                                                                                                         | When                                                                          |
| ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------- |
| `<dir> is not a Compose install from kouadm compose init`                                                                                                                       | `<dir>` lacks `compose.yaml` or `.env`, or one is not a regular file.         |
| `read the Compose project: ...`                                                                                                                                                 | Docker Compose cannot read the project, or it holds no service.               |
| `<dir> turns OpenBao on in .env, but Compose leaves it out: remove COMPOSE_PROFILES from your shell, or run kouadm compose update <dir> if its Compose file has no bao service` | Your shell sets `COMPOSE_PROFILES` without `openbao`, which overrides `.env`. |
| `<dir> runs no OpenBao, so it has no token to renew`                                                                                                                            | Encryption is off, or the key service is outside the Compose project.         |
| `<variable> is not set: <next>`                                                                                                                                                 | A token is missing, so none is renewed.                                       |
| `<variable> expired or was revoked: to replace it, <next>`                                                                                                                      | OpenBao refused this token.                                                   |
| `renew <variable>: ...: if OpenBao is locked or stopped, run kouadm compose up <dir> from a terminal`                                                                           | The renewal failed for another reason, such as a locked or stopped OpenBao.   |

`<variable>` is `API_MASTER_KEY_TOKEN`, `DEVICES_MASTER_KEY_TOKEN` or `BACKUP_MASTER_KEY_TOKEN`.
`<next>` is `run kouadm compose bao configure <dir>` when OpenBao runs in the `bao` service, and `follow the guide Encrypt a Compose install with OpenBao` when it was [set up by hand](/operate/guides/install/encrypt-a-compose-install-with-openbao/#if-you-set-openbao-up-by-hand).
More causes are in [If something goes wrong](/operate/guides/install/encrypt-a-compose-install-with-openbao/#if-something-goes-wrong).

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
