---
title: Add an operator
description: Sign an operator's certificate request, or make their key with --new-key, and register the certificate.
sidebar:
  order: 2
---

Signs an operator's certificate request and registers the certificate as an [operator](/operate/reference/client/conventions/#operator-names) through your current profile, so the operator's private key never leaves their machine. With `--new-key`, it makes the key itself and writes a whole new [profile](/operate/reference/client/conventions/#profiles). It prints nothing on success, and refuses to overwrite a file or a profile that already exists.

```sh
kouadm operators add <ca_dir> <name> --csr <file> [--days <n>] [--out <dir>]
kouadm operators add <ca_dir> <name> --new-key [--no-link --url <url>] [--days <n>] [--out <dir>]
```

## Arguments

| Argument or flag | Required         | Description                                                                                                                                                                                                |
| ---------------- | ---------------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `<ca_dir>`       | yes              | The folder holding `ca.pem` and `ca.key`.                                                                                                                                                                  |
| `<name>`         | yes              | The certificate's common name, which becomes the operator's name, following the [operator name rule](/operate/reference/client/conventions/#operator-names).                                               |
| `--csr`          | one of           | Sign the key of this certificate request, made by [`operators request`](/operate/reference/client/operators/request-an-operator-certificate/), and write no key.                                           |
| `--new-key`      | one of           | Make the operator's key here and write a whole profile named `<name>`, for your own profile or a bootstrap, since a key made for someone else must then reach them.                                        |
| `--url`          | with `--no-link` | The admin process's URL, `https://<host>[/<path>]`, such as `https://kourou-admin.example.com:3102`, allowed only with `--new-key --no-link`, since a registered profile takes your current profile's URL. |
| `--no-link`      | no               | With `--new-key`, call no admin API: write the profile and print the command that registers it.                                                                                                            |
| `--out`          | no               | With `--csr`, write `client.pem` and `ca.pem` into `<dir>/<name>`, `.` by default. With `--new-key`, write the profile into `<dir>/<name>` instead of the home, which stays untouched.                     |
| `--days`         | no               | How many days the certificate lasts, 365 by default, at least 1 and ending by the CA's expiry.                                                                                                             |

Registering calls the admin process with your current profile, so the command needs a working profile unless you pass `--no-link`.
With `--csr`, the requester's own profile already holds the URL and the key, so the folder `<name>` holds only the certificate and the CA certificate, which the requester copies next to their `client.key`.

## Example

Sign the request the new operator sent you:

```sh
kouadm operators add ./admin-ca bob --csr bob.csr --out ./handover
```

Make your own profile before the admin process is reachable, with `--new-key --no-link`; standard error says how to register it:

```sh
kouadm operators add ./admin-ca alice --new-key --url https://kourou-admin.example.com:3102 --no-link
```

```txt
Link it with: kouadm operators link alice
```

With `--out`, the command it prints carries `--home` with the absolute path of `--out`, so it works from any folder.
It carries `--home` too whenever the home was set with `--home` or the `KOUADM_HOME` variable.

## Output

With `--csr`, a folder `<name>` in `--out`, or the current folder:

| File         | Content                                                                 |
| ------------ | ----------------------------------------------------------------------- |
| `client.pem` | The operator's client certificate, valid for 365 days by default.       |
| `ca.pem`     | The CA certificate, which the admin server's certificate must chain to. |

With `--new-key`, a profile `<name>` in the home, or in `--out`, readable by its owner only:

| File         | Content                                                                 |
| ------------ | ----------------------------------------------------------------------- |
| `url`        | The admin process's URL.                                                |
| `client.pem` | The operator's client certificate, valid for 365 days by default.       |
| `client.key` | Its private key.                                                        |
| `ca.pem`     | The CA certificate, which the admin server's certificate must chain to. |

The new profile is not the default: [pick the default profile](/operate/reference/client/profiles/pick-the-default-profile/) to make it one.

## Errors

| Message                                                                                                           | When                                                                                                                                                            |
| ----------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `add takes exactly one of --csr and --new-key`                                                                    | Neither or both are given.                                                                                                                                      |
| `URL "<url>" is not https://<host>[/<path>]`                                                                      | The URL is not `https`.                                                                                                                                         |
| `--no-link: needs --url, ...`                                                                                     | `--no-link` comes without `--url`.                                                                                                                              |
| `--url: only with --no-link, ...`                                                                                 | `--url` comes without `--no-link`.                                                                                                                              |
| `--csr: not with --no-link or --url, ...`                                                                         | `--csr` comes with `--no-link` or `--url`.                                                                                                                      |
| `--days <n>: must be at least 1`                                                                                  | `--days` is below 1.                                                                                                                                            |
| `lasting <n> days, the <name> certificate would outlive the CA, which expires on <date>`                          | `--days` runs past the CA's expiry.                                                                                                                             |
| `the certificate request carries no ML-DSA key`                                                                   | The request's key is not ML-DSA.                                                                                                                                |
| `the certificate request names "<other>", not "<name>"`                                                           | The request's common name is not `<name>`.                                                                                                                      |
| `invalid operator name: ..., not "<name>"`                                                                        | The name breaks the operator name rule.                                                                                                                         |
| `<home>/<name> already exists, refusing to overwrite it`                                                          | A profile with this name exists.                                                                                                                                |
| `the name or the certificate is already an active operator's`                                                     | An active operator already has this name.                                                                                                                       |
| `... ; <name> is registered, revoke it with: kouadm [--home <dir>] [--profile <profile>] operators revoke <name>` | Writing the profile failed after the registration, so the certificate is registered with no profile; the command names the home and profile that registered it. |

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
