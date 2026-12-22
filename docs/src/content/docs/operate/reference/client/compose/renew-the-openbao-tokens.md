---
title: Renew the OpenBao tokens
description: Renew the two tokens Kourou uses the master key with, on a Compose install that runs its own OpenBao.
sidebar:
  order: 8
---

Renews `API_MASTER_KEY_TOKEN`, then `DEVICES_MASTER_KEY_TOKEN`, on a Compose install with [OpenBao in the project](/operate/reference/client/compose/start-a-compose-install/#with-openbao-in-the-project), whether it was made with `kouadm compose init --with-openbao` or [set up by hand](/operate/guides/install/encrypt-a-compose-install-with-openbao/).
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
```

## Output

One line per renewed token on standard output, with the validity OpenBao returned: 768 hours is 32 days.

## Errors

A token that cannot be renewed never keeps the other one from being renewed.
Every error exits with status 1, and when OpenBao refuses a renewal, its own error is printed above the message on standard error.

| Message                                                                                                     | When                                                                        |
| ----------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------- |
| `<dir> is not a Compose install from kouadm compose init`                                                   | `<dir>` lacks `compose.yaml` or `.env`, or one is not a regular file.       |
| `read the Compose project: ...`                                                                             | Docker Compose cannot read the project, or it holds no service.             |
| `<dir> runs no OpenBao, so it has no token to renew`                                                        | Encryption is off, or the key service is outside the Compose project.       |
| `<variable> is not set: finish the guide Encrypt a Compose install with OpenBao first`                      | A token is missing, so none is renewed.                                     |
| `<variable> expired or was revoked: create a new one with the guide Encrypt a Compose install with OpenBao` | OpenBao refused this token.                                                 |
| `renew <variable>: ...: if OpenBao is locked or stopped, run kouadm compose up <dir> from a terminal`       | The renewal failed for another reason, such as a locked or stopped OpenBao. |

`<variable>` is `API_MASTER_KEY_TOKEN` or `DEVICES_MASTER_KEY_TOKEN`.
For a refused token, follow [If something goes wrong](/operate/guides/install/encrypt-a-compose-install-with-openbao/#if-something-goes-wrong).

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
