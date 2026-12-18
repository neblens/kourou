---
title: Requirements
description: What a Kourou install needs, and which parts face which network.
sidebar:
  order: 1
---

A Kourou install needs four things, and nothing else to run.

- One Postgres database, version 18 or later.
- One S3-compatible bucket, or one directory on a single host.
- A link key pair, which signs and checks the download and upload links.
- The admin TLS certificates, which the `kouadm certs` command issues.

One install serves one or many organizations, starting with a `default` one.

## Network

- Only the devices API needs to face the public network, for the devices that download with a link.
- The services API serves clients with a key, and can stay on a private network or behind an address allow-list, unless you list web page origins in `API_UPLOAD_ORIGINS`: visitors' browsers then reach its chunk route.
- The admin process should stay on a private network, and it accepts only clients with an admin certificate.
- Postgres and the storage stay on a private network and are never reachable from outside.

[What you deploy](/operate/overview/#what-you-deploy) shows what each process does and who calls it.
