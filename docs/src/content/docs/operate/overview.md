---
title: Overview
description: What a Kourou install runs, who reaches which part, and what is not built yet.
---

Kourou stores trained models and serves the builds embedded devices run.
The teams calling it get a service account key from you, and you manage organizations, their limits and their service accounts with the `kouadm` CLI.

:::caution
Kourou is in alpha and still in development: while in alpha, a release can make breaking changes to the images, the configuration, the admin API and `kouadm`, so pin the release tag you deploy.
:::

## What you deploy

You run three Kourou processes next to one Postgres database and one bucket or directory, see the [requirements](/operate/guides/custom-deployment/requirements/).
The diagram shows each caller reaching only its own process, all three processes using Postgres, and only the two APIs reaching the storage, the dotted line marking the devices API's read-only access.

```mermaid
flowchart LR
  operator[Operators] -- admin certificate --> admin[Admin process]
  pipeline[Pipelines and platforms] -- key --> services[Services API]
  devices[Devices] -- link --> download[Devices API]
  admin --> db[(Postgres)]
  services --> db
  download --> db
  services --> storage[(Bucket or directory)]
  download -.-> storage
```

| Process       | Who calls it                                | What it does                                                            |
| ------------- | ------------------------------------------- | ----------------------------------------------------------------------- |
| Admin process | Operators, through the `kouadm` CLI         | Manages organizations, their limits and service accounts                |
| Services API  | Client software, with a service account key | Stores models, versions and builds, and mints upload and download links |
| Devices API   | Devices, with a signed link and no key      | Sends the one file a link opens, by byte range                          |

The files stay in your own bucket or directory, which no caller ever reaches directly.
[Requirements](/operate/guides/custom-deployment/requirements/#network) says which process faces which network, and [process separation](/operate/security/process-separation/) what each one holds.

## Concepts

| Concept         | What it is                                                                                              |
| --------------- | ------------------------------------------------------------------------------------------------------- |
| Install         | One deployment of the three processes, with its own database and its own bucket or directory.           |
| Organization    | A company or team using the install, and the unit of isolation: it never sees another one's data.       |
| Service account | The identity one piece of software calls the services API with, holding a key you create and show once. |
| Limit           | A cap you set per organization on build file size, storage or monthly downloads.                        |
| Link key pair   | The pair that signs links in the services API and checks them in the devices API.                       |
| Admin CA        | Your own certificate authority, which issues the admin server's certificate and every operator's.       |
| Operator        | A person running the install, holding a `kouadm` profile with their own registered client certificate.  |
| Migration       | A change to the database's tables, applied by the admin image before the processes start on a version.  |

[Organizations and service accounts](/operate/guides/organizations/organizations-and-service-accounts/) and [storage and download limits](/operate/guides/limits/storage-and-download-limits/) explain why these exist, and [the security model](/operate/security/) why the keys and certificates are split this way.

## What is not built yet

- There is no Helm chart for Kubernetes yet: today, [Deploy Kourou in production](/operate/guides/install/deploy-kourou-in-production/) covers a single host.
- Kourou does not convert models into builds: export and model checks are planned, and need isolated runners that open uploaded files away from the API and its credentials.
- Admin certificates cannot be renewed yet, see their validity in the [client conventions](/operate/reference/client/conventions/#profiles): you can [revoke an operator](/operate/guides/operations/manage-operator-access/#cut-off-an-operator) at once, but not extend a certificate.

Planned work and its discussion live in the [GitHub issues](https://github.com/neblens/kourou/issues).

## Next steps

- [Install kouadm](/operate/install-kouadm/): every operator task starts with it.
- [Quickstart](/operate/quickstart/): run a whole install on one host.
- [Security model](/operate/security/): the threats Kourou assumes and the boundaries it keeps.
