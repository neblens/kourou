---
title: Images
description: The container images each Kourou release publishes, their tags, platforms and user.
sidebar:
  order: 3
---

This page is for operators running Kourou as containers.
It lists the images each release publishes and the facts to know before running them.

| Process      | Image                            |
| ------------ | -------------------------------- |
| Services API | `ghcr.io/neblens/kourou-api`     |
| Devices API  | `ghcr.io/neblens/kourou-devices` |
| Admin        | `ghcr.io/neblens/kourou-admin`   |

- Every image is built for `linux/amd64` and `linux/arm64`.
- Each image starts its process as the only command, so arguments after the image name go to that process, such as `migrate up` for the admin image.
- Each process listens on its default port from the [configuration reference](/operate/reference/configuration/).
- The images hold no shell and run as the non-root user and group `65532`.

## Tags

- Every image carries the release tag as published, such as `v1.2.0` or `v1.3.0-rc.1`.
- `latest` points to the highest stable `vX.Y.Z` release.
- A prerelease never moves `latest`, and neither does a lower patch release published later.
- A prerelease switched to a full release moves `latest` to it when it is the highest.
