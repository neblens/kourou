---
title: Print the Compose file
description: Print the Compose file of this kouadm's release, to upgrade a Compose install.
sidebar:
  order: 3
---

Prints the Compose file of this `kouadm`'s release, the same one [create a Compose install](/operate/reference/client/compose/create-a-compose-install/) writes, to compare or manage the file yourself; [update a Compose install](/operate/reference/client/compose/update-a-compose-install/) does the upgrade.

```sh
kouadm compose file
```

## Example

```sh
kouadm compose file > compose.yaml
```

## Output

The Compose file on standard output, which reads its version and passwords from the `.env` next to it.

## Errors

Every error follows the [client conventions](/operate/reference/client/conventions/#errors).
