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

With [OpenBao in the project](/operate/reference/client/compose/start-a-compose-install/#with-openbao-in-the-project), it stops everything but OpenBao, so the next [`kouadm compose up`](/operate/reference/client/compose/start-a-compose-install/) asks for no unseal key.
It removes the `kourou` network, with or without OpenBao.

## Example

```sh
kouadm compose down kourou
```

```txt
Compose project kourou stopped, its data kept.
```

## Output

The line above on standard output.
With OpenBao in the project, a second line follows, naming OpenBao's service:

```txt
OpenBao keeps running in the openbao service, so the next kouadm compose up asks for no key unless it restarts.
```

## Errors

| Message                                                   | When                                                                  |
| --------------------------------------------------------- | --------------------------------------------------------------------- |
| `<dir> is not a Compose install from kouadm compose init` | `<dir>` lacks `compose.yaml` or `.env`, or one is not a regular file. |
| `read the Compose project: ...`                           | Docker Compose cannot read the project, or it holds no service.       |
| `stop the install: ...`                                   | `docker compose down` failed.                                         |

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
