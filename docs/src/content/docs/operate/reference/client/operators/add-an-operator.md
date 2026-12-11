---
title: Issue an operator profile
description: Issue an operator's client certificate, register it and write it into a new kouadm profile.
sidebar:
  order: 2
---

Issues an operator's client certificate, registers it as an [operator](/operate/reference/client/conventions/#operator-names) through your current profile, then writes it into a new [profile](/operate/reference/client/conventions/#profiles) of the home. It prints nothing on success, and refuses to overwrite a file or a profile that already exists.

```sh
kouadm operators add <ca_dir> <name> [--out <dir>] [--no-link --url <url>]
```

## Arguments

| Argument or flag | Required         | Description                                                                                                                                                                                      |
| ---------------- | ---------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `<ca_dir>`       | yes              | The folder holding `ca.pem` and `ca.key`.                                                                                                                                                        |
| `<name>`         | yes              | The profile's name and the certificate's common name, which becomes the operator's name, following the [operator name rule](/operate/reference/client/conventions/#operator-names).              |
| `--url`          | with `--no-link` | The admin process's URL, `https://<host>[/<path>]`, such as `https://kourou-admin.example.com:3102`, allowed only with `--no-link`, since a registered profile takes your current profile's URL. |
| `--out`          | no               | Write the profile into `<dir>/<name>` instead of the home, which stays untouched.                                                                                                                |
| `--no-link`      | no               | Call no admin API: write the profile and print the command that registers it.                                                                                                                    |

Registering calls the admin process with your current profile, so the command needs a working profile unless you pass `--no-link`, and the new profile reaches the same URL.

## Example

```sh
kouadm operators add ./admin-ca alice --out ./handover
```

With `--no-link`, standard error says how to register the profile:

```sh
kouadm operators add ./admin-ca alice --url https://kourou-admin.example.com:3102 --out ./handover --no-link
```

```txt
Link it with: kouadm --home /home/alice/handover operators link alice
```

The `--home` it prints is the absolute path of `--out`, so the command works from any folder.

## Output

A folder `<name>` in the home, or in `--out`, readable by its owner only:

| File         | Content                                                                 |
| ------------ | ----------------------------------------------------------------------- |
| `url`        | The admin process's URL.                                                |
| `client.pem` | The operator's client certificate, valid for 3650 days.                 |
| `client.key` | Its private key.                                                        |
| `ca.pem`     | The CA certificate, which the admin server's certificate must chain to. |

The new profile is not the default: [pick the default profile](/operate/reference/client/profiles/pick-the-default-profile/) to make it one.

## Errors

| Message                                                                                                           | When                                                                                                                                                            |
| ----------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `URL "<url>" is not https://<host>[/<path>]`                                                                      | The URL is not `https`.                                                                                                                                         |
| `--no-link: needs --url, ...`                                                                                     | `--no-link` comes without `--url`.                                                                                                                              |
| `--url: only with --no-link, ...`                                                                                 | `--url` comes without `--no-link`.                                                                                                                              |
| `invalid operator name: ..., not "<name>"`                                                                        | The name breaks the operator name rule.                                                                                                                         |
| `<home>/<name> already exists, refusing to overwrite it`                                                          | A profile with this name exists.                                                                                                                                |
| `the name or the certificate is already an active operator's`                                                     | An active operator already has this name.                                                                                                                       |
| `... ; <name> is registered, revoke it with: kouadm [--home <dir>] [--profile <profile>] operators revoke <name>` | Writing the profile failed after the registration, so the certificate is registered with no profile; the command names the home and profile that registered it. |

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
