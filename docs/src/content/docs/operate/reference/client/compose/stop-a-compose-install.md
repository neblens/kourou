---
title: Stop a Compose install
description: Remove the containers of a Compose install and keep its data, leaving its OpenBao running.
sidebar:
  order: 3
---

Removes the containers of an install made by [create a Compose install](/operate/reference/client/compose/create-a-compose-install/), and keeps the database, storage and OpenBao volumes.
It runs on the Docker host, through `docker compose`.

```sh
kouadm compose down <dir>
```

## Arguments

| Argument | Required | Description                                              |
| -------- | -------- | -------------------------------------------------------- |
| `<dir>`  | yes      | The install's folder, holding `compose.yaml` and `.env`. |

With the [bundled OpenBao](/operate/reference/client/compose/start-a-compose-install/#what-it-does-first), it stops everything but OpenBao, so the next [`kouadm compose up`](/operate/reference/client/compose/start-a-compose-install/) asks for its unseal key only if it is locked.
It removes the `kourou` network, with either key service.

## Example

```sh
kouadm compose down kourou
```

```txt
Compose project kourou stopped, its data kept.
```

## Output

The line above on standard output.
With the bundled OpenBao, a second line follows:

```txt
OpenBao is left as it was, so the next kouadm compose up asks for its unseal key only if it is locked.
```

## Errors

| Message                 | When                          |
| ----------------------- | ----------------------------- |
| `stop the install: ...` | `docker compose down` failed. |

Errors reading the install are those of [start a Compose install](/operate/reference/client/compose/start-a-compose-install/#errors).
Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
