---
title: Conventions
description: What every kouadm command and the Go admin library share, their profiles, sizes, output and errors.
sidebar:
  order: 1
---

`kouadm` and the Go admin library call the admin API over post-quantum mutual TLS with an operator's certificate, and `kouadm` also issues the keys and certificates an install needs, offline.
Run `kouadm help <command>` for a command's flags.

## Profiles

A profile is a folder of `$KOUADM_HOME` holding the admin process's URL and an operator's client certificate, which [issue an operator profile](/operate/reference/client/operators/add-an-operator/) writes.

| Flag or variable   | Meaning                                                                            |
| ------------------ | ---------------------------------------------------------------------------------- |
| `--profile <name>` | Use this profile instead of the default one                                        |
| `--home <dir>`     | Read and write the profiles in this folder instead of `$KOUADM_HOME`, never empty  |
| `$KOUADM_HOME`     | The folder holding the profiles, `kouadm` in your user config directory by default |

- The `organizations`, `service-accounts`, `limits`, `locations` and `operators` commands need a profile, except `operators link`, and the `profiles`, `certs` and `compose` commands work offline, except that `operators add` registers the new operator unless you pass `--no-link`.
- Without `--profile`, a command uses the profile [pick the default profile](/operate/reference/client/profiles/pick-the-default-profile/) names.
- A profile, a key or a certificate is never overwritten.
- An operator's certificate and the admin server certificate are valid for 365 days by default, set with `--days`, and the CA for 3650 days.
- A command prints `warning: ...` to standard error when its profile's certificate, or the admin server's, expires within 30 days, by your machine's clock.
- A command refuses to connect with an expired profile certificate, and names its expiry date.
- [Renew an operator's certificate](/operate/reference/client/operators/renew-an-operator/) before it expires.

## Operator names

An operator's name is its certificate's common name and its profile's folder name.
It holds 1 to 64 characters of `A-Z`, `a-z`, `0-9`, `.`, `_` and `-`, and is never `.`, `..` or `_default`.
The admin process serves only the certificates registered under such a name and not revoked, and answers `401` with an empty body to any other, so a command fails with `Unauthorized`, a `401` status, when its profile is unregistered or revoked.

## Go library

The Go admin library covers the commands that call the admin API, and [Set up a client](/operate/reference/client/set-up-a-client/) shows how to make a client from a profile.

- Profiles, certificates and Compose installs are `kouadm` only.
- It returns the types of the `core` module, such as `organization.Organization`, whose fields match the JSON fields each command's page lists.

## Sizes

- A size is a number of bytes, or a number followed by `KB`, `MB`, `GB` or `TB`, in powers of 1000, or `KiB`, `MiB`, `GiB` or `TiB`, in powers of 1024.
- Tables print sizes in powers of 1024, so `50GB` shows as `46.6 GiB`.
- JSON gives every size in bytes.

## Output

- A command prints a table, or JSON with `--json`, with the fields each command's page lists.
- In a table, `unlimited` stands for a limit of `-1` in JSON, and `default` and `-` for `null`.
- A list command and its Go library call fetch the admin API's pages themselves, so they always return every item.
- Times are in UTC, as RFC 3339.
- Warnings go to standard error, so a pipe keeps only the table or the JSON.
- Put an argument starting with `-` after `--`, as in `kouadm organizations create -- -name`.
- `kouadm --version` prints its release tag, such as `kouadm version v1.2.0`, or `kouadm version dev` for a build from source.

## Errors

A failed command prints one sentence to standard error and exits with status `1`.
The Go library returns the same sentence in an `*admin.Error`, with the HTTP status in `Status` and the sentence in `Message`.

| Message                                        | When                                                                      |
| ---------------------------------------------- | ------------------------------------------------------------------------- |
| `organization not found`                       | No organization has the ID given.                                         |
| `invalid request: ...`                         | An argument breaks a rule the admin API checks, which the sentence names. |
| `profile "<name>": ...`                        | The profile named, or the default one, is missing from the home.          |
| `... already exists, refusing to overwrite it` | An offline command would overwrite a file or a profile.                   |
| `Unauthorized`                                 | The profile's certificate is unregistered or revoked, a `401`.            |

A missing or refused certificate, key exchange or TLS version fails the handshake, with no HTTP status, while an unregistered or revoked certificate answers `401` with an empty body.
A client certificate over its budget answers `429` with `Retry-After`, each certificate having its own budget per tier.
