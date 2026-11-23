# Domain model

```mermaid
erDiagram
  ORGANISATION ||--o{ SYSTEM : registers
  ORGANISATION ||--o{ MODEL : owns
  ORGANISATION ||--o{ PROFILE : names
  MODEL ||--o{ VERSION : has
  MODEL ||--o| SAMPLE_SET : has
  UPLOAD |o--|| VERSION : "stores"
  VERSION ||--o{ BUILD : "is exported as"
  PROFILE |o--o{ BUILD : "is recorded on"
  SAMPLE_SET |o--o{ BUILD : "calibrates"
  SYSTEM ||--o{ SUBSCRIPTION : holds
```

## Concepts

| Concept      | Definition                                                                                                  | Example                                              |
| ------------ | ----------------------------------------------------------------------------------------------------------- | ---------------------------------------------------- |
| Organisation | A company or team using Kourou, owning its systems, models and profiles, within an optional storage limit   | A machine maker, or one of its divisions             |
| System       | A client the operator registered in one organisation, with its own access, withdrawn at any time            | A fleet management platform, a training pipeline     |
| Model        | A named trained model                                                                                       | A person detector                                    |
| Version      | One uploaded iteration of a model, in a supported input format, that never changes once stored              | The detector's third version, as safetensors         |
| Upload       | A file sent in parts, resumable until it completes or is cancelled                                          | A 4 GB version cut halfway and resumed               |
| Build        | A version converted for one runtime, in one quantization, traceable to its version                          | The third version for LiteRT in int8                 |
| Profile      | Named export choices for one kind of device: runtime, input size, quantization                              | "Door camera": ONNX Runtime, 640x640, int8           |
| Sample set   | Representative inputs for a model, already prepared the way it expects, reused across its versions          | 500 preprocessed camera frames                       |
| Subscription | A system's request to be notified of upload and export events                                               | The platform's webhook endpoint                      |
| Download link | A link a trusted system gives a device, valid for one build and a short time                               | A link to the int8 build, valid a few minutes        |

## Formats

| Kind         | Supported                                                                                       |
| ------------ | ----------------------------------------------------------------------------------------------- |
| Input        | safetensors with its configuration file (well-known architectures), TensorFlow SavedModel (one archive), PyTorch exported program (`.pt2`) |
| Runtime      | ONNX Runtime, LiteRT, ExecuTorch (plain processor only)                                         |
| Quantization | fp32 (default), fp16, int8, int4, calibrated with a sample set                                  |

## Rules

- A system sees and changes only its organisation's resources, and another organisation's resource answers like a missing one.
- A request without a valid key is refused, learning nothing about what exists.
- An install starts with one default organisation, so a single company needs no setup.
- Only the admin API creates organisations, sets their storage limits and registers or withdraws systems.
- An organisation's used storage counts its versions, builds and sample sets.
- An upload or export that would push an organisation past its storage limit is refused, naming the limit.
- A storage limit of `-1` means unlimited storage, and the default organisation starts at `-1`.
- Every upload and export notification carries the model's used storage, per version, per build and in total.
- A version's name is unique within its model, and a second upload with the same name is refused.
- A damaged or unsupported upload is refused with a clear reason.
- A plain `.pt` file is refused, since rebuilding the model needs the team's own code.
- A version is deleted only when no build uses it, otherwise the refusal lists the builds.
- An unfinished upload is cancelled after a fixed limit, and its parts are removed.
- Exporting the same version with the same choices returns the existing build.
- A build records its version, quantization, profile choices and sample set, so editing a profile leaves existing builds unchanged.
- A failed export says why, and never falls back to another runtime or quantization.
- After each export, the build and the original answer the same sample inputs, random ones when the model has no sample set, and a build beyond the difference the team accepts is marked failed with the measured difference.
- Profiles are never shared between organisations.
- A download link is checked when the download starts, so a long download finishes after the link expires.
