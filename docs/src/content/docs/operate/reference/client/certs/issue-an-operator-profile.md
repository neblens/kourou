---
title: Issue an operator profile
description: Issue an operator's client certificate into a new kouadm profile.
sidebar:
  order: 3
---

Issues an operator's client certificate into a new [profile](/operate/reference/client/conventions/#profiles) of `$KOUADM_HOME`. It works offline, prints nothing on success, and refuses to overwrite a file or a profile that already exists.

```sh
kouadm certs profile <ca_dir> <name> <url>
```

## Arguments

| Argument or flag | Required | Description                                                                                          |
| ---------------- | -------- | ---------------------------------------------------------------------------------------------------- |
| `<ca_dir>`       | yes      | The folder holding `ca.pem` and `ca.key`.                                                            |
| `<name>`         | yes      | The profile's name, a single folder name other than `_default`, also the certificate's common name.  |
| `<url>`          | yes      | The admin process's URL, `https://<host>[/<path>]`, such as `https://kourou-admin.example.com:3102`. |

## Example

```sh
kouadm certs profile ./admin-ca alice https://kourou-admin.example.com:3102
```

## Output

A folder `<name>` in `$KOUADM_HOME`, readable by its owner only:

| File         | Content                                                                 |
| ------------ | ----------------------------------------------------------------------- |
| `url`        | The admin process's URL.                                                |
| `client.pem` | The operator's client certificate, valid for 3650 days.                 |
| `client.key` | Its private key.                                                        |
| `ca.pem`     | The CA certificate, which the admin server's certificate must chain to. |

The new profile is not the default: [pick the default profile](/operate/reference/client/profiles/pick-the-default-profile/) to make it one.

## Errors

| Message                                                         | When                                          |
| --------------------------------------------------------------- | --------------------------------------------- |
| `URL "<url>" is not https://<host>[/<path>]`                    | The URL is not `https`.                       |
| `invalid profile name "<name>"`                                 | The name is `_default`, `.`, or holds a path. |
| `<KOUADM_HOME>/<name> already exists, refusing to overwrite it` | A profile with this name exists.              |

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
