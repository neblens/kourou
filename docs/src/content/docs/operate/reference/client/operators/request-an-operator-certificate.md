---
title: Request an operator certificate
description: Make a new operator's key on their own machine and print the certificate request the CA holder signs.
sidebar:
  order: 5
---

Makes a new [profile](/operate/reference/client/conventions/#profiles) holding the admin process's URL and a new private key, and prints the certificate request that [`operators add --csr`](/operate/reference/client/operators/add-an-operator/) signs, so the key never leaves this machine. It works offline.

```sh
kouadm operators request <name> --url <url> [--out <dir>]
```

## Arguments

| Argument or flag | Required | Description                                                                                                                                      |
| ---------------- | -------- | ------------------------------------------------------------------------------------------------------------------------------------------------ |
| `<name>`         | yes      | The profile's name and the certificate's common name, following the [operator name rule](/operate/reference/client/conventions/#operator-names). |
| `--url`          | yes      | The admin process's URL, `https://<host>[/<path>]`, such as `https://kourou-admin.example.com:3102`.                                             |
| `--out`          | no       | Write the profile into `<dir>/<name>` instead of the home.                                                                                       |

## Example

```sh
kouadm operators request bob --url https://kourou-admin.example.com:3102 > bob.csr
```

## Output

The certificate request, in PEM, on standard output.

A folder `<name>` in the home, or in `--out`, readable by its owner only:

| File         | Content                                                |
| ------------ | ------------------------------------------------------ |
| `url`        | The admin process's URL.                               |
| `client.key` | The ML-DSA private key, which never leaves the folder. |

The profile has no certificate yet: once the CA holder returns `client.pem` and `ca.pem`, copy them into the folder.

## Errors

| Message                                                  | When                                    |
| -------------------------------------------------------- | --------------------------------------- |
| `--url: needed, ...`                                     | `--url` is missing.                     |
| `URL "<url>" is not https://<host>[/<path>]`             | The URL is not `https`.                 |
| `invalid operator name: ..., not "<name>"`               | The name breaks the operator name rule. |
| `<home>/<name> already exists, refusing to overwrite it` | A profile with this name exists.        |

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
