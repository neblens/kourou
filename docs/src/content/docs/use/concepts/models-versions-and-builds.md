---
title: Models, versions and builds
description: Why a model declares the builds it accepts, what a version holds, and why a build is one opaque file.
sidebar:
  order: 1
---

A model declares up front which builds it accepts, so a pipeline can never start uploading a build nobody planned for.

For example, "Defect detector" declares `onnxruntime` in `fp32` and `int8`, and `litert` in `int8`.
Its version `1.4.0` then holds at most those three builds, one file each.

## Models

- A model is the long-lived identity of a trained model, such as "Defect detector", in your organization.
- It declares each runtime it targets, and the quantizations allowed for that runtime, when you [create the model](/use/reference/api/models/create-a-model/).
- [List formats](/use/reference/api/formats/list-formats/) gives the runtimes and quantizations the install accepts.
- You can [add a build](/use/reference/api/models/add-a-build/) later, or [delete one](/use/reference/api/models/delete-a-build/), which refuses new uploads of it while the builds already uploaded stay and still download.
- A model always accepts at least one build.
- Two models of one organization never share a name, as [create a model](/use/reference/api/models/create-a-model/#errors) details.
- [Deleting a model](/use/reference/api/models/delete-a-model/) deletes its versions, builds, unfinished uploads and tags with it, for good.

## Versions

- A version is a label for one trained iteration of a model, such as `1.4.0`, and holds no file of its own.
- It gathers the builds made from that iteration, at most one per declared runtime and quantization.
- Two versions of one model never share a name, ignoring case.
- [Deleting a version](/use/reference/api/versions/delete-a-version/) deletes its builds and unfinished uploads, for good.
- [Protecting a version](/use/reference/api/versions/protect-a-version/) refuses with `409` the deletion of the version, of any of its builds and of its model, while its builds still download.
- Protect a version while a release pins it, so devices can roll back to it, and unprotect it when it is safe to delete.

## Builds

- A build is the one file a device runs, for one version, in one runtime and quantization.
- Kourou never opens the file: it checks the SHA-256 you declared, applies the size cap, and stores the bytes as they are.
- An upload holds its runtime and quantization in the version until it is stored, canceled or expired, so two pipelines cannot store the same build twice.
- [Deleting a build](/use/reference/api/builds/delete-a-build/) frees its storage and its runtime and quantization, so you can upload a corrected file.

## IDs, not names

- Every request finds a model, a version or a build by the ID that creating it returned, never by its name.
- IDs never change, so a fleet platform can store them, while a name is only what people read.

## Next steps

- [Upload a build](/use/guides/upload-a-build/): create a model and a version, and store a build.
- [Signed links](/use/concepts/signed-links/): how a device downloads a build without a key.
- [Storage and download limits](/use/concepts/storage-and-download-limits/): what each build counts toward.
