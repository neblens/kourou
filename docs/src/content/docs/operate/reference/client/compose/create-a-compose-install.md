---
title: Create a Compose install
description: Write a Docker Compose install for one host, with its settings, keys and certificates, and add an operator profile.
sidebar:
  order: 1
---

Writes a Docker Compose install for one host into a new folder, with its settings, keys and certificates, and adds an operator profile that reaches it, to register once the install runs. It works offline, and writes nothing until every check passes.

```sh
kouadm compose init <dir> --ca <ca_dir> [--with-ca] [--devices-url <url>] [--admin-host <host>]... [--operator <name>] [--version <tag>] [--storage fs|s3] [--with-openbao]
```

## Arguments

| Argument or flag | Required | Description                                                                                                                                                                                                                                                                           |
| ---------------- | -------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `<dir>`          | yes      | The install's folder, created if missing, refused unless empty.                                                                                                                                                                                                                       |
| `--ca`           | yes      | The folder holding `ca.pem` and `ca.key`, outside `<dir>`.                                                                                                                                                                                                                            |
| `--with-ca`      | no       | Issue a new CA into `--ca` first, as [issue a CA](/operate/reference/client/certs/issue-a-ca/) does.                                                                                                                                                                                  |
| `--devices-url`  | no       | The public devices root that download links point at, `https://<host>[/<path>]` or `http://` to localhost, `http://localhost:3101` by default.                                                                                                                                        |
| `--admin-host`   | no       | A DNS name or IP address on the admin server certificate, repeated for each one, `localhost` by default. The first one goes in the profile's URL.                                                                                                                                     |
| `--operator`     | no       | The name of the profile to add to the home, `admin` by default, following the [operator name rule](/operate/reference/client/conventions/#operator-names).                                                                                                                            |
| `--version`      | no       | The release tag the images use, `kouadm`'s own release by default.                                                                                                                                                                                                                    |
| `--storage`      | no       | Where builds are stored: `fs` for the `storage` folder, or `s3` for a bucket you set in `.env`, `fs` by default.                                                                                                                                                                      |
| `--with-openbao` | no       | Add an [OpenBao](https://openbao.org) service that holds the master key encrypting builds, to [set up](/operate/guides/install/encrypt-a-compose-install-with-openbao/) before the first start. It needs Kourou v0.2.0-rc.3 or later: an older `--version` stores builds unencrypted. |

## Example

```sh
kouadm compose init kourou --with-ca --ca ./kourou-ca
```

```txt
Compose project for Kourou v1.2.0 written to kourou, operator profile admin added.
Next:
  cd kourou
  sudo chown -R 65532:65532 secrets storage
  kouadm compose up .
  kouadm operators link admin
  kouadm --profile admin organizations list
```

When a home was set with `--home` or the `KOUADM_HOME` variable, the last two lines carry `--home <absolute path>`.
With `--storage s3`, the line `  edit .env: set S3_ENDPOINT, S3_BUCKET and the S3 access keys` comes right before `  kouadm compose up .`.
With `--with-openbao`, so does the line `  set up OpenBao with the guide Encrypt a Compose install with OpenBao`, after the S3 one.

## Output

The next steps on standard output, and these files in `<dir>`:

| File                    | Mode | Content                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                           |
| ----------------------- | ---- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `compose.yaml`          | 0644 | The Compose file of the release, as [print the Compose file](/operate/reference/client/compose/print-the-compose-file/) prints it.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                |
| `.env`                  | 0600 | `KOUROU_VERSION`, `DEVICES_URL`, and a random 64-character hex password for the database owner and for each process, see [configuration](/operate/guides/custom-deployment/configuration/#docker-compose). With `--storage s3`, also `STORAGE_DRIVER=s3` and empty `S3_ENDPOINT`, `S3_REGION`, `S3_BUCKET`, `API_S3_ACCESS_KEY_ID`, `API_S3_SECRET_ACCESS_KEY`, `DEVICES_S3_ACCESS_KEY_ID`, `DEVICES_S3_SECRET_ACCESS_KEY`, `ADMIN_S3_ACCESS_KEY_ID` and `ADMIN_S3_SECRET_ACCESS_KEY`. With `--with-openbao`, also the driver, URL and name of the master key for the services API and the devices API, without their tokens, which only your OpenBao can create. |
| `secrets/`              | 0700 | The link key pair, the admin server certificate and key, and `ca.pem`, never the CA key.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                          |
| `storage/`              | 0700 | Empty, for the builds.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                            |
| `compose.override.yaml` | 0644 | With `--with-openbao` only: the `openbao` service and its volume.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |
| `openbao.hcl`           | 0644 | With `--with-openbao` only: OpenBao's configuration.                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                              |

The profile is written as [issue an operator profile](/operate/reference/client/operators/add-an-operator/) does, with the URL `https://<first admin host>:3102`, but not registered: the admin process refuses it until you run [`kouadm operators link`](/operate/reference/client/operators/link-an-operator/) from `<dir>`, after [`kouadm compose up`](/operate/reference/client/compose/start-a-compose-install/).
If a step fails after writing started, the folder is removed, and a CA created by `--with-ca` stays.

## Errors

| Message                                                                         | When                                                                         |
| ------------------------------------------------------------------------------- | ---------------------------------------------------------------------------- |
| `<dir> is not an empty directory`                                               | `<dir>` holds a file, or is a file.                                          |
| `load the CA from <ca_dir>: ...`                                                | `--ca` holds no CA and `--with-ca` is absent.                                |
| `--ca <ca_dir> is inside <dir>, keep the CA out of the project`                 | `--ca` is `<dir>` or inside it.                                              |
| `invalid operator name: ..., not "<name>"`                                      | `--operator` breaks the operator name rule.                                  |
| `<home>/<name> already exists, refusing to overwrite it`                        | A profile named as `--operator` exists, or `--with-ca` meets an existing CA. |
| `--devices-url "<url>" is not https://<host>[/<path>], or http:// to localhost` | The devices URL breaks the rule above.                                       |
| `--devices-url "<url>" holds a $, which Compose would read as a variable`       | The devices URL holds a `$`.                                                 |
| `kouadm is not a release build, so pass --version ...`                          | This `kouadm` carries no release tag and `--version` is absent.              |
| `--version "<tag>" is not an image tag`                                         | `--version` is not a valid image tag.                                        |
| `--storage "<value>" is unknown: use fs or s3`                                  | `--storage` is neither `fs` nor `s3`.                                        |

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
