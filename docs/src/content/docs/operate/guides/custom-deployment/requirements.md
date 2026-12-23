---
title: Requirements
description: What a Kourou install needs, and which parts face which network.
sidebar:
  order: 1
---

A Kourou install needs five things, and nothing else to run.

- One Postgres database, version 18 or later.
- One S3-compatible bucket, or one directory on a single host.
- One key service, OpenBao or Vault Enterprise, with a Transit engine and a key in it: no process starts without it, see [encrypt builds and subscription secrets at rest](/operate/guides/custom-deployment/encrypt-builds-at-rest/).
- A link key pair, which signs and checks the download and upload links.
- The admin TLS certificates, which the `kouadm certs` command issues.

A [Kubernetes install](/operate/guides/kubernetes/deploy-kourou-on-kubernetes/) takes Kubernetes 1.30 or later and a bucket, never a directory, since its pods share no folder.

One install serves one or many organizations, starting with a `default` one.

## S3 time limits

Kourou gives up on an S3 service that is too slow, the install's own bucket and every [storage location](/operate/guides/storage-locations/declare-a-storage-location/) alike:

| Operation                                                                  | Limit                                                       |
| -------------------------------------------------------------------------- | ----------------------------------------------------------- |
| Connecting                                                                 | 5 seconds                                                   |
| Starting, canceling or deleting an upload or a file, and checking a bucket | 20 seconds                                                  |
| The first response of a download                                           | 10 seconds per try                                          |
| A chunk the bucket stops reading or answering                              | 60 seconds, never counted while the client is still sending |

## Network

- Only the devices API needs to face the public network, for the devices that download with a link.
- The services API serves clients with a key, and can stay on a private network or behind an address allow-list, unless you list web page origins in `API_UPLOAD_ORIGINS`: visitors' browsers then reach its chunk route.
- The admin process should stay on a private network, and it accepts only clients with an admin certificate.
- Postgres and the storage stay on a private network and are never reachable from outside.
- The key service is reached by the three processes and the migrations, over `https` on any network you do not fully control.

[What you deploy](/operate/overview/#what-you-deploy) shows what each process does and who calls it.
