---
title: Requirements
description: What a Kourou install needs, and which parts face which network.
---

This page is for operators planning a Kourou install.
It lists what the install needs and which network each part faces.

A Kourou install needs four things, and nothing else to run.

- One Postgres database, version 18 or later.
- One S3-compatible bucket, or one directory on a single host.
- A link key pair, which signs and checks the download and upload links.
- The admin TLS certificates, which the `kouadm certs` command issues.

One install serves one or many organisations, starting with a `default` one.

## Network

- Only the devices API needs to face the public network, for the devices that download with a link.
- The services API serves clients with a key, and can stay on a private network or behind an address allow-list.
- The admin process should stay on a private network, and it accepts only clients with an admin certificate.
- Postgres and the storage stay on a private network and are never reachable from outside.

[What you deploy](/operate/overview/#what-you-deploy) shows what each process does and who calls it.

## Next steps

- [Get the Kourou images](/operate/guides/get-the-images/) of a release.
- [Create the keys and certificates](/operate/guides/create-keys-and-certificates/) the install needs.
- [Set up the database](/operate/guides/set-up-the-database/) and its users.
- [Run Kourou behind a proxy](/operate/guides/run-behind-a-proxy/) to publish the devices API.
