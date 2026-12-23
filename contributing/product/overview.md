# Product overview

This page explains why Kourou exists, who calls it, what is in scope today and what is deliberately left out. Most design choices elsewhere in these docs trace back to a problem listed here.

Kourou stores trained models and turns them into builds ready for embedded devices. A company runs it in its own cloud, next to its own data, rather than sending its models to a third party.

## The problem

Teams that ship machine learning models to devices (cameras, robots, industrial sensors) tend to hit the same wall once they have more than a handful of models.

Trained models end up on workstations and shared folders, and nothing says which file is which version. A file can be replaced or damaged without anyone noticing.

A trained model is also not what a device runs. Each team converts it by hand for the device's runtime, with its own scripts, so two builds of one version can differ and nobody can trace a build on a device back to the version it came from. Shrinking a model for a small device (quantization) is an expert step done by hand, and easy to get wrong.

Finally, delivery is fragile. Devices fetch large files over slow, unstable links, and a permanent key baked into every device is one leak away from exposing every model.

## Who calls Kourou

Kourou has no user interface. Its clients are software: a fleet management platform, a training pipeline, a site relay that caches builds for a factory. The people behind them are ML and MLOps engineers. Devices and operators are described in the [developer overview](https://kourou.neblens.com/use/overview/) and the [operator overview](https://kourou.neblens.com/operate/overview/).

## Scope

- **Storage**: model storage (safetensors, TensorFlow and PyTorch files), model deletion, model tags, resumable uploads.
- **Delivery**: device downloads over signed links.
- **Notifications**: webhooks when a build is stored, or when storage is freed.
- **Access**: organizations, their usage and limits.
- **Installation**: Docker Compose on one host, or a Helm chart for Kubernetes, each encrypting what it stores with a key held in OpenBao or Vault Enterprise. The Compose install ships an OpenBao.

Today a build is a file the team uploads, which Kourou never opens, see [hostile uploads](https://kourou.neblens.com/operate/security/hostile-uploads/). [concepts.md](concepts.md) defines the vocabulary.

Kourou is a single public edition, source-available under the Elastic License 2.0, which forbids offering it to third parties as a hosted service. The SDKs stay under the MIT license, so a customer can embed them in its own product, see [licenses](../development/codebase.md#licenses). A hosted offering, if one exists, is a separate application calling the admin API, never extra code in this repository: a need it has lands here as a generic admin feature an operator could use too.

## Roadmap

These are planned but not built yet:

- **Export**: inspecting an uploaded model, turning it into builds for ONNX Runtime, LiteRT and ExecuTorch, quantized builds with or without calibration, reusable export profiles, and comparing each build with its source version.
- **Sample sets**: one set of example inputs per model, calibrating quantization and comparing each build, which records the set it used.
  The docs site's [roadmap](https://kourou.neblens.com/roadmap/) publishes this list without dates, so update it in the same change.

Export and model checks require opening uploaded files, which Kourou refuses to do today. They return once a worker can run them in isolated runners, see [the security model](../architecture/security.md#hostile-files) and [ADR 0003](../adr/0003-runner-jobs-volume.md).

## Non-goals, for now

- People signing in to Kourou directly.
- Building or training models.
- Devices passing builds to each other, or downloading only the parts that changed.
- Builds for microcontrollers, or accelerated for a specific chip vendor.
- Measuring task-specific accuracy (such as detection scores) or build speed.
- Progress updates during an export.
