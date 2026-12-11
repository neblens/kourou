---
title: Pick the default profile
description: Make a profile the one kouadm uses when --profile is absent.
sidebar:
  order: 1
---

Makes a [profile](/operate/reference/client/conventions/#profiles) the one `kouadm` uses whenever `--profile` is absent.

```sh
kouadm profiles use <name>
```

## Arguments

| Argument or flag | Required | Description                  |
| ---------------- | -------- | ---------------------------- |
| `<name>`         | yes      | A profile of `$KOUADM_HOME`. |

## Example

```sh
kouadm profiles use admin
```

It prints nothing on success.

## Output

None: it writes the name into the `_default` file of `$KOUADM_HOME`.

## Errors

| Message                                                 | When                                          |
| ------------------------------------------------------- | --------------------------------------------- |
| `profile "<name>": stat ...: no such file or directory` | `$KOUADM_HOME` has no profile with this name. |

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
