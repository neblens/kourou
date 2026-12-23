---
title: Restart a Compose install
description: Restart Kourou so it reads .env and secrets again, leaving its OpenBao running and unlocked.
sidebar:
  order: 4
---

Applies any pending migration, recreates the containers of the services API, the devices API and the admin process, so they read `.env` and `secrets` again, then checks that both APIs answer.
It runs on the Docker host, through `docker compose`, and also recreates Postgres when its settings changed.

```sh
kouadm compose restart <dir>
```

## Arguments

| Argument | Required | Description                                              |
| -------- | -------- | -------------------------------------------------------- |
| `<dir>`  | yes      | The install's folder, holding `compose.yaml` and `.env`. |

[OpenBao in the project](/operate/reference/client/compose/start-a-compose-install/#what-it-does-first) keeps running, so an unlocked one asks for no unseal key and no terminal is needed.
When it is locked, or a token is missing or refused, it asks for the same keys as [`kouadm compose up`](/operate/reference/client/compose/start-a-compose-install/#prompts), before it stops anything: a wrong key leaves Kourou running.

Transfers in progress are cut, and clients resume them.

:::caution
Do not use `docker compose restart` instead: it does not read `.env` again, and without service names it also restarts OpenBao, which locks it.
:::

## Example

```sh
kouadm compose restart kourou
```

```txt
Compose project kourou started: the services API and the devices API answer.
```

## Output

The line above on standard output, once both APIs answer.
Standard error first says `Restarting Kourou: transfers in progress are cut, and clients resume them.`

## Errors

| Message                                                                             | When                                                                              |
| ----------------------------------------------------------------------------------- | --------------------------------------------------------------------------------- |
| `<dir> has no key service yet, so it is not restarted: run kouadm compose up <dir>` | The install has no key service, as after an update from v0.1. Nothing is stopped. |

The other errors are those of [start a Compose install](/operate/reference/client/compose/start-a-compose-install/#errors).
