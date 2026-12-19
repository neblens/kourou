---
title: Overview
description: What Kourou does for the software that uploads builds and sends them to devices.
---

Kourou stores your trained models and gets their builds onto your embedded devices, such as cameras, robots and industrial sensors, even over networks that drop.
You call it over HTTP with a key from your operator, through the `kourou` CLI, the Go SDK, the Node SDK or `curl`.

## How a build reaches a device

The diagram shows a pipeline uploading a build, Kourou notifying a fleet platform, and the platform handing a device a link to download it.

```mermaid
sequenceDiagram
  participant P as Training pipeline
  participant K as Kourou
  participant F as Fleet platform
  participant D as Device
  P->>K: upload the build
  K-)F: webhook: build stored
  F->>K: request a download link
  K-->>F: short-lived link
  F-->>D: pass the link on
  D->>K: download, resuming if cut
```

1. Your pipeline uploads the build, and resumes from the last byte Kourou received if the connection drops, see [upload a build](/use/guides/upload-a-build/).
2. Kourou calls your webhook once the build is stored, and again when a build, version or model is deleted or an upload is canceled, see [receive build notifications](/use/guides/receive-build-notifications/).
3. Your fleet platform mints a short-lived link for that build and hands it to the device, see [send a build to a device](/use/guides/send-a-build-to-a-device/).
4. The device downloads with the link alone, no key, and resumes where it stopped after a cut.

## Concepts

| Concept         | What it is                                                                                                                                             |
| --------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Organization    | The company or team your models belong to: your key sees only its models.                                                                              |
| Service account | The identity your software calls with: your operator creates it and shows its key once.                                                                |
| Model           | A trained model, such as "Defect detector", declaring the runtimes and quantizations it accepts, which you can add to or delete from, but never empty. |
| Version         | One trained iteration of a model, such as `1.4.0`, holding at most one build per runtime and quantization.                                             |
| Build           | The one file a device runs, for one version, in one runtime (`onnxruntime`, `litert`, `executorch`) and quantization (`fp32`, `fp16`, `int8`, `int4`). |
| Tag             | A `key=value` pair on a model, such as `project=acme`, grouping models and optionally capping their storage.                                           |
| Upload          | The resumable sending of one build file in ordered chunks, to an upload link, until Kourou stores it.                                                  |
| Signed link     | A short-lived signed URL that opens one file with no key: a download link for a build, or an upload link for an upload.                                |
| Subscription    | An `https` URL Kourou calls each time a build is stored.                                                                                               |

[Models, versions and builds](/use/concepts/models-versions-and-builds/), [signed links](/use/concepts/signed-links/) and [storage and download limits](/use/concepts/storage-and-download-limits/) explain why these exist and how they behave.
Kourou does not convert models into builds yet: you upload each build file yourself, and export is on the [roadmap](/roadmap/).

## Next steps

- [Quickstart](/use/quickstart/): store a model and download its first build in about ten minutes.
- [Set up a client](/use/guides/set-up-a-client/): install the CLI, the Go SDK or the Node SDK.
