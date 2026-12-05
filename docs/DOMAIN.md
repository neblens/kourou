# Domain model

```mermaid
erDiagram
  ORGANISATION ||--o{ SERVICE_ACCOUNT : registers
  ORGANISATION ||--o{ MODEL : owns
  MODEL ||--o{ VERSION : has
  MODEL ||--o{ PROFILE : "is exported with"
  MODEL ||--o{ TAG : "is labelled by"
  MODEL ||--o| SAMPLE_SET : has
  UPLOAD |o--|| VERSION : "stores"
  VERSION ||--o{ BUILD : "is exported as"
  PROFILE |o--o{ BUILD : "is recorded on"
  SAMPLE_SET |o--o{ BUILD : "calibrates"
  SERVICE_ACCOUNT ||--o{ SUBSCRIPTION : holds
```

## Concepts

| Concept      | Definition                                                                                                  | Example                                              |
| ------------ | ----------------------------------------------------------------------------------------------------------- | ---------------------------------------------------- |
| Organisation | A company or team using Kourou, owning its service accounts and models, within an optional storage limit and its archive size cap, which defaults to the install's   | A machine maker, or one of its divisions             |
| Service account | The identity a client uses, registered by the operator in one organisation, with its own key, withdrawn at any time | The training pipeline's account                  |
| Model        | A named trained model                                                                                       | A person detector                                    |
| Version      | One uploaded iteration of a model, as one archive in a supported input format with a check state, that never changes once stored | The detector's third version, as a tar.gz of safetensors |
| Tag          | A key with one value set on a model, to group and report on models                                          | `project=acme`                                       |
| Upload       | An archive sent in byte ranges, resumable until it completes, is cancelled or its lifetime ends                  | A 4 GB version cut halfway and resumed               |
| Build        | A version converted for one runtime, in one quantization, traceable to its version                          | The third version for LiteRT in int8                 |
| Profile      | Named export choices on a model for one kind of device: runtime, input size, quantization                   | "Door camera": ONNX Runtime, 640x640, int8           |
| Sample set   | Representative inputs for a model, already prepared the way it expects, reused across its versions          | 500 preprocessed camera frames                       |
| Subscription | A service account's request to be notified of upload and export events                                               | The platform's webhook endpoint                      |
| Signed link | A link the API signs for one file and a short time, to upload a version's file or to give a device one build                               | A link to the int8 build, valid a few minutes        |

## Formats

| Kind         | Supported                                                                                       |
| ------------ | ----------------------------------------------------------------------------------------------- |
| Input        | safetensors with its `config.json` in a tar or tar.gz archive, then TensorFlow SavedModel (one archive), PyTorch exported program (`.pt2`) |
| Runtime      | ONNX Runtime, LiteRT, ExecuTorch (plain processor only)                                         |
| Quantization | fp32 (default), fp16, int8, int4, calibrated with a sample set                                  |

## Rules

- A service account sees and changes only its organisation's resources, and another organisation's resource answers like a missing one.
- A request without a valid key is refused, learning nothing about what exists.
- An install starts with one default organisation, so a single company needs no setup.
- Only the admin API creates organisations, sets their storage limits and registers or withdraws service accounts.
- An organisation's used storage counts its versions, the received parts of their unfinished uploads, builds and sample sets.
- An upload or export that would push an organisation past its storage limit is refused, naming the limit.
- A storage limit of `-1` means unlimited storage, and the default organisation starts at `-1`.
- Every upload and export notification carries the model's used storage, per version, per build and in total.
- A version holds one archive, with its SHA-256 checked on arrival.
- A stored version is checked in an isolated runner, goes from pending to accepted or refused with a reason, and its verdict is final.
- A check refuses an archive that is not a tar or tar.gz, is truncated, or holds an unsafe entry: a link, device, FIFO, sparse file, absolute or `..` path, duplicate, or more than 10,000 entries.
- A check requires a `config.json` (a JSON object of at most 1 MiB) and a well-formed `model.safetensors`, at the archive's root or under one top folder.
- A check does not yet restrict the architecture or read the model's inputs and outputs.
- A check that fails for a reason of the install leaves the version pending and is retried.
- Organisation, service account, model, version and profile names are 1 to 64 characters, with no control character or surrounding space, and are never unique.
- A model appears once registered, and an upload never creates one.
- Deleting a model removes its versions, unfinished uploads, tags, profiles, builds and sample set at once, and their files in the background.
- A model carries one value per tag key, and setting a key again replaces its value.
- A model's used storage counts in full toward each of its tags.
- A tag key is 1 to 63 characters of `a-z`, `0-9`, `.`, `_` or `-`, starting with a letter or digit, a value is 1 to 255 characters other than `.` or `..` with no invisible character, and a model carries at most 20 tags.
- Another organisation's tag answers like a missing one.
- A damaged or unsupported upload is refused with a clear reason.
- A plain `.pt` file is refused, since rebuilding the model needs the team's own code.
- A pickle file (`.bin`, `.pt`, `.pth`, `.pkl`, `.ckpt`) in an archive is refused, since loading it runs code.
- Deleting a version removes its builds at once, and their files in the background.
- An unfinished upload is cancelled when the lifetime chosen as it starts ends, and its parts are removed.
- An archive over its organisation's size cap is refused, naming the cap.
- Exporting the same version with the same choices returns the existing build.
- A build records its version, quantization, profile choices and sample set, so editing a profile leaves existing builds unchanged.
- A failed export says why, is final, and never falls back to another runtime or quantization.
- After each export, the build and the original answer the same sample inputs, random ones when the model has no sample set, and a build beyond the difference the team accepts is marked failed with the measured difference.
- A profile belongs to one model and names one runtime and one quantization, fp32 when none is given.
- A profile naming an unsupported runtime or quantization is refused when saved, and today only `onnxruntime` and `fp32` are supported.
- Only versions accepted by their check are exported.
- A build's file names its build, its version and the version's SHA-256.
- A model carries at most one profile per runtime and quantization pair.
- A version accepted by its check gets one build per profile of its model.
- A profile applies to versions accepted after it is set, and removing it keeps the builds already made.
- A signed link is checked when the upload or download starts, so a long transfer finishes after the link expires.
