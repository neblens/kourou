---
title: Overview
description: What a Kourou install runs, who reaches which part, and what is not built yet.
---

This section is for the people who run a Kourou install in their own cloud.
It covers what you deploy, which part each caller reaches, and what is not built yet.

Kourou stores trained models and serves the builds embedded devices run.
The teams calling it get a service account key from you, and you manage organisations, their limits and their service accounts with the `kouadm` CLI.

## What you deploy

You run three Kourou processes next to one Postgres database and one bucket or directory, see the [requirements](/operate/requirements/).
The diagram shows each caller reaching only its own process, and only the processes reaching the data.

```mermaid
flowchart LR
  pipeline[Pipelines and platforms] -- key --> services[Services API]
  devices[Devices] -- link --> download[Devices API]
  operator[Operators] -- admin certificate --> admin[Admin process]
  services --> data[(Postgres and storage)]
  download --> data
  admin --> data
```

| Process       | Who calls it                                | What it does                                                            |
| ------------- | ------------------------------------------- | ----------------------------------------------------------------------- |
| Services API  | Client software, with a service account key | Stores models, versions and builds, and mints upload and download links |
| Devices API   | Devices, with a signed link and no key      | Sends the one file a link opens, by byte range                          |
| Admin process | Operators, through the `kouadm` CLI         | Manages organisations, their limits and service accounts                |

The files stay in your own bucket or directory, which no caller ever reaches directly.
[Requirements](/operate/requirements/#network) says which process faces which network, and [security](/operate/security/#each-process-holds-only-what-it-needs) what each one holds.

## What is not built yet

Kourou is early.

- There is no Helm chart or Docker Compose file yet: both are planned, for Kubernetes and for small installs.
- Kourou does not convert models into builds: export and model checks are planned, and need isolated runners that open uploaded files away from the API and its credentials.
- Admin certificates cannot be renewed yet, see their validity in the [kouadm CLI reference](/operate/reference/kouadm-cli/#commands).

Planned work and its discussion live in the [GitHub issues](https://github.com/neblens/kourou/issues).

## Next steps

- [Requirements](/operate/requirements/): what an install needs to run.
- [Create the keys and certificates](/operate/guides/create-keys-and-certificates/) the processes start with.
