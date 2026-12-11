---
title: Architecture overview
description: What runs in a Kourou install, who talks to which part, and how a build reaches a device.
---

This page shows evaluators and operators what they deploy when they run Kourou, and which part each caller talks to.

## What you deploy

You run three Kourou processes next to one Postgres database and one bucket or directory.

```mermaid
flowchart LR
  pipeline[Your pipelines and platforms] -- key --> services[Services API]
  devices[Your devices] -- link --> download[Devices API]
  operator[Your operators] -- admin certificate --> admin[Admin process]
  services --> data[(Postgres and storage)]
  download --> data
  admin --> data
```

| Process       | Who calls it                                | What it does                                                            |
| ------------- | ------------------------------------------- | ----------------------------------------------------------------------- |
| Services API  | Your software, with a service account key   | Stores models, versions and builds, and mints upload and download links |
| Devices API   | Your devices, with a signed link and no key | Sends the one file a link opens, by byte range                          |
| Admin process | Your operators, through the `kouadm` CLI    | Manages organisations, their limits and service accounts                |

- Your files stay in your own bucket or directory, which no caller ever reaches directly.
- The devices API can read the storage but never write to it, and it can check a link but never create one.
- The admin process never handles a model or a file.

## How a build reaches a device

```mermaid
sequenceDiagram
  participant P as Training pipeline
  participant K as Kourou
  participant F as Fleet platform
  participant D as Device
  P->>K: upload the build in chunks
  K->>K: check the SHA-256
  K-)F: webhook: build stored
  F->>K: request a download link
  K-->>F: link, valid 1 minute to 1 day
  F-->>D: pass the link on
  D->>K: download, resuming if cut
```

1. Your pipeline declares the build's size and SHA-256, so Kourou refuses a file over a limit before it is sent.
2. It sends the file in chunks, and resumes from the last byte Kourou received if the connection drops.
3. Kourou stores the build only if its SHA-256 matches, then calls your webhook.
4. Your fleet platform asks for a download link valid from 1 minute to 1 day, 1 hour by default, and hands it to the device.
5. The device downloads with that link and no key, resuming by byte range after a cut.

## What is not there yet

- Kourou does not convert a model into builds, so nothing in it ever opens an uploaded file.
