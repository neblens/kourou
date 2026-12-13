---
title: Sign a certificate request
description: Sign an operator's certificate request with your CA and print the client certificate, registering nothing.
sidebar:
  order: 3
---

Signs an operator's certificate request, made by [`operators request`](/operate/reference/client/operators/request-an-operator-certificate/) or [`operators renew --request`](/operate/reference/client/operators/renew-an-operator/), and prints the client certificate. It works offline, registers nothing, and never sees the operator's key.

```sh
kouadm certs sign <ca_dir> <csr_file> [--days <n>]
```

## Arguments

| Argument or flag | Required | Description                                                                                                                                                      |
| ---------------- | -------- | ---------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `<ca_dir>`       | yes      | The folder holding `ca.pem` and `ca.key`, from [issue a CA](/operate/reference/client/certs/issue-a-ca/).                                                        |
| `<csr_file>`     | yes      | The file holding exactly one PEM certificate request, whose common name follows the [operator name rule](/operate/reference/client/conventions/#operator-names). |
| `--days`         | no       | How many days the certificate lasts, 365 by default, at least 1 and ending by the CA's expiry.                                                                   |

## Example

```sh
kouadm certs sign ./admin-ca bob.csr > client.pem
```

## Output

The client certificate, in PEM, on standard output.

## Errors

| Message                                                                                  | When                                         |
| ---------------------------------------------------------------------------------------- | -------------------------------------------- |
| `load the CA from <ca_dir>: ...`                                                         | `<ca_dir>` holds no CA.                      |
| `expected exactly one PEM certificate request`                                           | The file holds no request, or more than one. |
| `the certificate request carries no ML-DSA key`                                          | The request's key is not ML-DSA.             |
| `the certificate request's signature: ...`                                               | The request's signature does not verify.     |
| `--days <n>: must be at least 1`                                                         | `--days` is below 1.                         |
| `lasting <n> days, the <name> certificate would outlive the CA, which expires on <date>` | `--days` runs past the CA's expiry.          |

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
