---
title: Signed links
description: Why devices download with a short-lived signed link instead of a key, what a link opens, and what stops it working.
sidebar:
  order: 2
---

A key on a device would expose every model of your organization the day one device is stolen, so a device downloads only with a signed link, which opens one build for a short time.

## How a link works

- A client holding your key [creates a download link](/use/reference/api/builds/create-a-download-link/) for one build, and hands it to the device through your own channel.
- The link carries a signature over the file's path, the service account that minted it and an expiry, so it cannot be altered or reused for another file.
- The device [downloads the build](/use/reference/api/builds/download-a-build/) with the link alone, from the devices API, and never learns the key.
- Your own tools also download through a link: the CLI and the Go SDK mint one with your key for you.
- An upload uses the same kind of link, on the services API, returned when you [start an upload](/use/reference/api/builds/start-an-upload/), and an upload link never downloads.

## What a link opens

- A download link opens one build for as long as you choose when minting it, within the bounds of [create a download link](/use/reference/api/builds/create-a-download-link/).
- A download that started runs to its end after the link expires, but a resume needs a link that has not, see [download a build](/use/reference/api/builds/download-a-build/).
- A download link names the devices API, which your operator sets, rather than the services API you call.
- Its signature is post-quantum, which makes a link a few KB long.

## What stops a link working

- Its expiry.
- Withdrawing the service account that minted it, which your operator does when the software is retired or its key leaks.
- Rotating the install's link signing keys, which your operator does and which voids every open link.

A key rotation leaves the links that key minted working.
Every invalid link answers the same `403`, whatever is wrong with it, so mint a new one.

## Next steps

- [Send a build to a device](/use/guides/send-a-build-to-a-device/): mint a link, hand it on, and check the file.
- [Download a build](/use/reference/api/builds/download-a-build/): every header and answer of the devices API.
- [Models, versions and builds](/use/concepts/models-versions-and-builds/): what a link points at.
