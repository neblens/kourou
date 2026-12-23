---
title: Link an operator
description: Register the certificate of a kouadm profile as an operator straight in the database, to bootstrap or upgrade an install.
sidebar:
  order: 3
---

Registers the client certificate of the [profile](/operate/reference/client/conventions/#profiles) `<name>` as an operator straight in the database, so it works when no operator can call the admin process yet: for the first operator of an install that [`compose up` did not register](/operate/reference/client/compose/start-a-compose-install/#first-operator), and for each operator of an install upgraded from an earlier release. It reads the profile's `client.pem` and a CA certificate, never a key, calls no admin API, and registering the same name and certificate twice succeeds without change.

```sh
kouadm operators link <name> [--output compose|sql] [--project <dir>] [--ca <ca.pem>]
```

## Arguments

| Argument or flag | Required | Description                                                                                                                                                 |
| ---------------- | -------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `<name>`         | yes      | The profile's name, which must be the certificate's common name, following the [operator name rule](/operate/reference/client/conventions/#operator-names). |
| `--output`       | no       | `compose` runs the registration in the database of a Compose install, `sql` prints it, `compose` by default.                                                |
| `--project`      | no       | For `compose` only: the folder `kouadm compose init` wrote, the current directory by default, never empty.                                                  |
| `--ca`           | no       | For `sql` only, and then required: the admin CA certificate file the profile's certificate must chain to, such as `ca.pem`.                                 |

With `compose`, the CA is the profile's own `ca.pem`, since `secrets/` belongs to the containers' user once [`compose up`](/operate/reference/client/compose/start-a-compose-install/) has run, and the folder must hold the `compose.yaml` and `.env` that `kouadm compose init` wrote.
The statement runs through `docker compose` in the `postgres` service, as the database owner, so run the command where Docker reaches the install.

## Example

On a Compose install, from its folder:

```sh
kouadm operators link admin
```

On Kubernetes or a custom deployment, print the statement and run it as the database owner:

```sh
kouadm operators link admin --output sql --ca ./admin-ca/ca.pem | psql "$MIGRATE_DATABASE_URL"
```

## Output

With `compose`, the output of `psql` on standard output.
With `sql`, one statement on standard output, `SELECT admin.register_operator('<name>', '<fingerprint>');`, where the fingerprint is the hex SHA-256 of the certificate.

## Errors

| Message                                                            | When                                                           |
| ------------------------------------------------------------------ | -------------------------------------------------------------- |
| `invalid operator name: ..., not "<name>"`                         | The name breaks the operator name rule.                        |
| `<home>/<name>/client.pem names the operator "<cn>", not "<name>"` | The certificate's common name is not `<name>`.                 |
| `--output sql needs --ca <ca.pem>`                                 | `--output sql` without `--ca`.                                 |
| `--ca is for --output sql, compose reads the profile's ca.pem`     | `--ca` with `--output compose`.                                |
| `--project is for --output compose`                                | `--project` with `--output sql`.                               |
| `--project: empty`                                                 | `--project ""`.                                                |
| `--output "<value>": want compose or sql`                          | `--output` is neither.                                         |
| `register <name> through docker compose: ...`                      | `docker compose` or `psql` failed, such as a stopped database. |
| `operator <name> is already active with another certificate: ...`  | Another certificate holds the name: register under a new name. |

An unreadable profile, a certificate that is expired or not issued by the CA, and a folder that is not a Compose install also fail with a sentence naming the file or folder.
Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
