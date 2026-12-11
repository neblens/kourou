---
title: kouadm CLI
description: Every kouadm command, for operators running a Kourou install.
sidebar:
  order: 1
---

The `kouadm` CLI calls the admin API over post-quantum mutual TLS, and issues the certificates and keys an install needs.
This page lists its commands for operators; run `kouadm help <command>` for a command's flags, and see [manage organisations](/operate/guides/manage-organisations/) for the tasks.

## Profiles and shared flags

A profile holds the admin URL and an operator's client certificate, which `kouadm certs profile` writes.

| Flag or variable   | Meaning                                                                            |
| ------------------ | ---------------------------------------------------------------------------------- |
| `--profile <name>` | Use this profile instead of the default one                                        |
| `--json`           | Print JSON instead of a table                                                      |
| `$KOUADM_HOME`     | The folder holding the profiles, `kouadm` in your user config directory by default |

- `profiles use <name>` picks the default profile, used whenever `--profile` is absent.
- A profile is never overwritten.

## Commands

| Command                                                                                                          | What it does                                                                         |
| ---------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------ |
| `profiles use <name>`                                                                                            | Make a profile the default                                                           |
| `organisations list`                                                                                             | List every organisation, with its limits and used storage                            |
| `organisations create <name>`                                                                                    | Create an organisation                                                               |
| `organisations usage [<org_id>] [--month YYYY-MM]`                                                               | Show the bytes downloaded in a UTC month and the download limit                      |
| `limits show [<org_id>]`                                                                                         | Show the limits of one organisation or every one                                     |
| `limits set <org_id> [--file-size <size\|default>] [--storage <size\|unlimited>] [--download <size\|unlimited>]` | Set one or more of an organisation's limits together                                 |
| `service-accounts list <org_id>`                                                                                 | List an organisation's service accounts                                              |
| `service-accounts create <org_id> <name>`                                                                        | Create a service account and print its key, shown once                               |
| `service-accounts withdraw <org_id> <service_account_id>`                                                        | Withdraw a service account, refusing its key and its links from then on              |
| `certs ca <dir>`                                                                                                 | Issue a new CA into `<dir>` as `ca.pem` and `ca.key`                                 |
| `certs server <ca_dir> <host>...`                                                                                | Issue the admin server certificate for DNS names or IP addresses                     |
| `certs profile <ca_dir> <name> <url>`                                                                            | Issue an operator's client certificate into a new profile of `$KOUADM_HOME`          |
| `certs link-keys <dir>`                                                                                          | Generate the key pair that signs links, as `link-signing.key` and `link-signing.pub` |

The `certs` commands work offline, issue certificates valid for 3650 days, and never overwrite a file or a profile, see [create keys and certificates](/operate/guides/create-keys-and-certificates/).
