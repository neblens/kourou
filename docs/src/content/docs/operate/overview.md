---
title: Overview
description: What a Kourou install runs, who reaches which part, and what is not built yet.
---

Kourou stores trained models and serves the builds embedded devices run.
The teams calling it get a service account key from you, and you manage organizations, their limits, their service accounts and storage locations with the `kouadm` CLI.

## What you deploy

You run three Kourou processes next to one Postgres database, one bucket or directory and one key service, OpenBao or Vault Enterprise, see the [requirements](/operate/guides/custom-deployment/requirements/).
The diagram shows each caller reaching only its own process, all three processes using Postgres and the key service, and the two APIs reaching the storage, the dotted line marking the devices API's read-only access.
The admin process reaches the storage too, only to check it for the [diagnostic](/operate/reference/client/install/write-a-diagnostic/), once you set its storage variables.
You install them [with Docker Compose on one host](/operate/guides/install/deploy-kourou-in-production/), [on Kubernetes with the Helm chart](/operate/guides/kubernetes/deploy-kourou-on-kubernetes/), which takes a bucket and no directory, or your own way from the [images](/operate/guides/custom-deployment/get-the-images/).

```mermaid
flowchart LR
  operator[Operators] -- admin certificate --> admin[Admin process]
  pipeline[Pipelines and platforms] -- key --> services[Services API]
  devices[Devices] -- link --> download[Devices API]
  admin --> db[(Postgres)]
  services --> db
  download --> db
  admin --> keys[Key service]
  services --> keys
  download --> keys
  services --> storage[(Bucket or directory)]
  download -.-> storage
```

| Process       | Who calls it                                | What it does                                                            |
| ------------- | ------------------------------------------- | ----------------------------------------------------------------------- |
| Admin process | Operators, through the `kouadm` CLI         | Manages organizations, limits, service accounts and storage locations   |
| Services API  | Client software, with a service account key | Stores models, versions and builds, and mints upload and download links |
| Devices API   | Devices, with a signed link and no key      | Sends the one file a link opens, by byte range                          |

The files stay in your own bucket or directory, and in the buckets of your [storage locations](/operate/guides/storage-locations/attach-a-storage-location/), which no caller ever reaches directly.
[Requirements](/operate/guides/custom-deployment/requirements/#network) says which process faces which network, and [process separation](/operate/security/process-separation/) what each one holds.

## Concepts

| Concept          | What it is                                                                                                                         |
| ---------------- | ---------------------------------------------------------------------------------------------------------------------------------- |
| Install          | One deployment of the three processes, with its own database and its own bucket or directory.                                      |
| Organization     | A company or team using the install, and the unit of isolation: it never sees another one's data.                                  |
| Service account  | The identity one piece of software calls the services API with, holding a key you create and show once.                            |
| Limit            | A cap you set per organization on build file size, storage or monthly downloads.                                                   |
| Storage location | An S3 bucket you declare under a name, with a key pair for each API. It keeps the build files of the organizations attached to it. |
| Link key pair    | The pair that signs links in the services API and checks them in the devices API.                                                  |
| Key service      | An OpenBao or Vault Enterprise that keeps the master key and encrypts and decrypts for Kourou through its Transit engine.          |
| Master key       | The key in your key service that encrypts what Kourou stores, which Kourou never sees.                                             |
| Admin CA         | Your own certificate authority, which issues the admin server's certificate and every operator's.                                  |
| Operator         | A person running the install, holding a `kouadm` profile with their own registered client certificate.                             |
| Migration        | A change to the database's tables, applied by the admin image before the processes start on a version.                             |

[Organizations and service accounts](/operate/guides/organizations/organizations-and-service-accounts/) and [storage and download limits](/operate/guides/limits/storage-and-download-limits/) explain why these exist, and [the security model](/operate/security/) why the keys and certificates are split this way.

## What is not built yet

- Kourou does not convert models into builds: the teams calling it upload each build file.

The [roadmap](/roadmap/) lists what is planned.

## Next steps

- [Install kouadm](/operate/install-kouadm/): every operator task starts with it.
- [Quickstart](/operate/quickstart/): run a whole install on one host.
- [Security model](/operate/security/): the threats Kourou assumes and the boundaries it keeps.
