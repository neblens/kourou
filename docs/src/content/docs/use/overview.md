---
title: Overview
description: What Kourou does for the software that uploads builds and sends them to devices.
---

Kourou stores your trained models and gets their builds onto your embedded devices, such as cameras, robots and industrial sensors, even over networks that drop.
You call it over HTTP with a key from your operator, through the `kourou` CLI, the Go SDK or `curl`.

:::caution
`v0.1.0-rc.N` is a release candidate for 0.1.0: a later candidate can still change the API, the `kourou` CLI and the Go SDK if a defect requires it, and its release notes list each change, so pin the SDK and CLI tag you build against.
Nothing is promised to stay compatible beyond the 0.1 series.
:::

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
2. Kourou calls your webhook once the build is stored, see [receive build notifications](/use/guides/receive-build-notifications/).
3. Your fleet platform mints a short-lived link for that build and hands it to the device, see [send a build to a device](/use/guides/send-a-build-to-a-device/).
4. The device downloads with the link alone, no key, and resumes where it stopped after a cut.

## Concepts

| Concept         | What it is                                                                                                                                             |
| --------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Organization    | The company or team your models belong to: your key sees only its models.                                                                              |
| Service account | The identity your software calls with: your operator creates it and shows its key once.                                                                |
| Model           | A trained model, such as "Defect detector", declaring once the runtimes and quantizations it accepts.                                                  |
| Version         | One trained iteration of a model, such as `1.4.0`, holding at most one build per runtime and quantization.                                             |
| Build           | The one file a device runs, for one version, in one runtime (`onnxruntime`, `litert`, `executorch`) and quantization (`fp32`, `fp16`, `int8`, `int4`). |
| Tag             | A `key=value` pair on a model, such as `project=acme`, grouping models and optionally capping their storage.                                           |
| Download link   | A short-lived signed URL that opens one build, with no key.                                                                                            |
| Subscription    | An `https` URL Kourou calls each time a build is stored.                                                                                               |

## Next steps

- [Quickstart](/use/quickstart/): store a model and download its first build in about ten minutes.
- [Set up a client](/use/guides/set-up-a-client/): install the CLI or the Go SDK.
