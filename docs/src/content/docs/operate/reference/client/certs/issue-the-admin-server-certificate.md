---
title: Issue the admin server certificate
description: Issue the certificate the admin process serves, for the names or addresses operators use.
sidebar:
  order: 2
---

Issues the certificate the admin process serves, for the DNS names or IP addresses operators reach it at. It works offline, prints nothing on success, and refuses to overwrite a file that already exists.

```sh
kouadm certs server <ca_dir> <host>... [--days <n>]
```

## Arguments

| Argument or flag | Required         | Description                                                                                               |
| ---------------- | ---------------- | --------------------------------------------------------------------------------------------------------- |
| `<ca_dir>`       | yes              | The folder holding `ca.pem` and `ca.key`, from [issue a CA](/operate/reference/client/certs/issue-a-ca/). |
| `<host>`         | yes, one or more | A DNS name or IP address on the certificate, the first one its common name.                               |
| `--days <n>`     | no               | How many days the certificate lasts, 365 by default, from 1 to the CA's expiry.                           |

## Example

```sh
kouadm certs server ./admin-ca kourou-admin.example.com 10.0.0.12
```

## Output

Two files in `<ca_dir>`:

| File               | Mode | Content                                                                      |
| ------------------ | ---- | ---------------------------------------------------------------------------- |
| `admin-server.pem` | 0644 | The server certificate, valid for 365 days by default, for `ADMIN_TLS_CERT`. |
| `admin-server.key` | 0600 | Its private key, for `ADMIN_TLS_KEY`.                                        |

## Errors

| Message                                                              | When                                           |
| -------------------------------------------------------------------- | ---------------------------------------------- |
| `load the CA from <ca_dir>: ...`                                     | `<ca_dir>` holds no CA.                        |
| `<ca_dir>/admin-server.pem already exists, refusing to overwrite it` | The folder already holds a server certificate. |

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
