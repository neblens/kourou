# Product brief

## Pitch

Kourou stores trained models and turns them into builds ready for embedded devices, self-hosted in the customer's own cloud.

## Problem

- Trained models sit on workstations and shared folders, with nothing saying which file is which version.
- A file can be replaced or damaged without anyone noticing.
- A trained model is not what a device runs: each team converts it by hand for the device's runtime, with its own scripts.
- Two builds of one version can differ, and nobody can trace a build on a device back to its version.
- Shrinking a model for a small device (quantization) is an expert step done by hand, and easy to get wrong.
- Devices fetch large files over slow, unstable links, and a permanent key on every device is one leak away from exposing every model.

## Users

- Kourou has no user interface: its clients are software such as a fleet management platform, a training pipeline or a site relay, each calling with a service account the company registers.
- The people behind those clients are ML and MLOps engineers.
- Devices only download builds, over links a trusted client gives them.

## Solution

Features are shaped as pitches in the Notion [Product backlog](https://app.notion.com/p/42be2309ac1c81bcb647e8f7e8593532), grouped by epic.

| Epic          | Features                                                                                                       |
| ------------- | -------------------------------------------------------------------------------------------------------------- |
| Storage       | Model storage (safetensors), Model deletion, Model tags, Resumable uploads, TensorFlow models, PyTorch models |
| Delivery      | Device downloads                                                                                               |
| Notifications | Upload notifications                                                                                           |
| Access        | Organisation usage, Organisation limits, Deployment                                                            |

Later cycles: the Export epic (Export builds for ONNX Runtime, LiteRT builds, ExecuTorch builds, Quantized builds, Calibrated quantization, Export profiles, Export validation) and Model checks.

- One public edition under the MIT license.
- A hosted offering is a separate application calling the admin API.

## Non-goals (for now)

- People signing in to Kourou directly.
- Building or training models.
- Devices passing builds to each other, or downloading only the parts that changed.
- Builds for microcontrollers, or accelerated for a specific chip vendor.
- Task-specific accuracy (detection scores) or build speed measurement.
- Progress updates during an export.
- Kourou opening, checking or converting uploaded models.
