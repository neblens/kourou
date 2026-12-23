---
title: Update a Compose install
description: Move a Compose install to this kouadm's release, keeping its passwords and settings.
sidebar:
  order: 4
---

Writes the Compose file of this `kouadm`'s release into an install made by [create a Compose install](/operate/reference/client/compose/create-a-compose-install/), and sets its version in `.env`, keeping every other setting, to [upgrade](/operate/guides/install/upgrade-a-compose-install/) it.
It works offline, and changes nothing until every check passes.

```sh
kouadm compose update <dir> [--version <tag>]
```

## Arguments

| Argument or flag | Required | Description                                                        |
| ---------------- | -------- | ------------------------------------------------------------------ |
| `<dir>`          | yes      | The install's folder, holding `compose.yaml` and `.env`.           |
| `--version`      | no       | The release tag the images use, `kouadm`'s own release by default. |

## Example

```sh
kouadm compose update kourou
```

```txt
Compose project kourou updated to Kourou v1.3.0.
Next:
  cd kourou
  kouadm compose down .
  kouadm compose up .
```

When `.env` sets no `*_MASTER_KEY_DRIVER` and no `*_MASTER_KEY_URL`, the line `    from a terminal, since it sets OpenBao up and shows its two keys once` follows, since the next `up` [sets OpenBao up](/operate/reference/client/compose/start-a-compose-install/#setting-openbao-up).

## Output

The next steps on standard output, and two files rewritten in `<dir>`:

| File           | Change                                                                                                                                         |
| -------------- | ---------------------------------------------------------------------------------------------------------------------------------------------- |
| `compose.yaml` | Replaced by the Compose file of the release, as [print the Compose file](/operate/reference/client/compose/print-the-compose-file/) prints it. |
| `.env`         | `KOUROU_VERSION` set to the tag, every other line, the file's mode and its owner kept.                                                         |

`compose.override.yaml`, `secrets` and `storage` stay as they are.

- The OpenBao of the Compose file, the service `bao`, follows the release: when its version changes, the next [`kouadm compose up`](/operate/reference/client/compose/start-a-compose-install/) restarts it locked and asks for the unseal key.

## Errors

| Message                                                                | When                                                                                                     |
| ---------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------- |
| `kouadm is not a release build, so pass --version ...`                 | This `kouadm` carries no release tag and `--version` is absent.                                          |
| `--version "<tag>" is not an image tag`                                | `--version` is not a valid image tag.                                                                    |
| `<dir>/.env lacks <names>, which this release's Compose file requires` | `.env` has no line setting a variable the new release requires, so add it and rerun. Nothing is changed. |
| `<path> is owned by <uid>:<gid>, which this user cannot keep, ...`     | The files belong to another user: run the command as that user or with `sudo`. Nothing is changed.       |
| `<dir>/.env not replaced, <dir>/compose.yaml restored: ...`            | `.env` could not be replaced, so `compose.yaml` was put back.                                            |

A `<dir>` that is not a Compose install fails as for [start a Compose install](/operate/reference/client/compose/start-a-compose-install/#errors).
Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
