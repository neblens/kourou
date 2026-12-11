---
title: Issue a CA
description: Issue a new admin CA, which signs the admin server certificate and every operator profile.
sidebar:
  order: 1
---

Issues a new admin CA, which signs the admin server certificate and every operator's certificate. It works offline, prints nothing on success, and refuses to overwrite a file that already exists.

```sh
kouadm certs ca <dir>
```

## Arguments

| Argument or flag | Required | Description                                   |
| ---------------- | -------- | --------------------------------------------- |
| `<dir>`          | yes      | The folder to write into, created if missing. |

## Example

```sh
kouadm certs ca ./admin-ca
```

## Output

| File     | Mode | Content                                                          |
| -------- | ---- | ---------------------------------------------------------------- |
| `ca.pem` | 0644 | The CA certificate, an ML-DSA certificate valid for 3650 days.   |
| `ca.key` | 0600 | The CA private key, which stays on the machine issuing profiles. |

A folder this command creates is readable by its owner only.

## Errors

| Message                                                 | When                           |
| ------------------------------------------------------- | ------------------------------ |
| `<dir>/ca.pem already exists, refusing to overwrite it` | The folder already holds a CA. |

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
