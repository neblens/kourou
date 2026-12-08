# Domain model

```mermaid
erDiagram
  ORGANISATION ||--o{ SERVICE_ACCOUNT : registers
  ORGANISATION ||--o{ MODEL : owns
  MODEL ||--o{ VERSION : has
  VERSION ||--o{ BUILD : has
  MODEL ||--o{ TAG : "is labelled by"
  UPLOAD |o--|| VERSION : "stores"
  UPLOAD |o--|| BUILD : "stores"
  SERVICE_ACCOUNT ||--o{ SUBSCRIPTION : holds
```

## Concepts

| Concept      | Definition                                                                                                  | Example                                              |
| ------------ | ----------------------------------------------------------------------------------------------------------- | ---------------------------------------------------- |
| Organisation | A company or team using Kourou, owning its service accounts and models, within an optional storage limit and its archive size cap, which defaults to the install's   | A machine maker, or one of its divisions             |
| Service account | The identity a client uses, registered by the operator in one organisation, with its own key, withdrawn at any time | The training pipeline's account                  |
| Model        | A named trained model, declaring at creation the builds it accepts, each a runtime with its quantizations | A person detector declaring `onnxruntime` in `fp32` and `int8` |
| Version      | One uploaded iteration of a model, as one opaque file with its SHA-256 checked on arrival, that never changes once stored | The detector's third version, as a tar.gz of safetensors |
| Build        | A file the client built from one version, for one runtime in one quantization, uploaded under that version | The detector's third version for `onnxruntime` in `int8` |
| Tag          | A key with one value set on a model, to group and report on models                                          | `project=acme`                                       |
| Upload       | A version's or a build's file sent in byte ranges, resumable until it completes, is cancelled or its lifetime ends                  | A 4 GB version cut halfway and resumed               |
| Subscription | A service account's request to be notified of upload events                                               | The platform's webhook endpoint                      |
| Signed link | A link the API signs for one file and a short time, to upload a version's or a build's file                  | A link to upload the third version, valid an hour    |

## Rules

- A service account sees and changes only its organisation's resources, and another organisation's resource answers like a missing one.
- A request without a valid key is refused, learning nothing about what exists.
- An install starts with one default organisation, so a single company needs no setup.
- Only the admin API creates organisations, sets their storage limits and registers or withdraws service accounts.
- An organisation's used storage counts its versions, its builds and the received parts of their unfinished uploads.
- An upload that would push an organisation past its storage limit is refused, naming the limit.
- A storage limit of `-1` means unlimited storage, and the default organisation starts at `-1`.
- Every upload notification carries the model's used storage, per version and in total.
- A version holds one opaque file, with its SHA-256 checked on arrival.
- Kourou never opens a version's file: it accepts any format and checks nothing but its size cap and SHA-256.
- A build holds one opaque file, with its SHA-256 checked on arrival and its organisation's size cap applied, and Kourou never opens it.
- A build is labelled with a runtime, `onnxruntime`, `litert` or `executorch`, and a quantization, `fp32` by default, `fp16`, `int8` or `int4`.
- A model declares at least one build when registered, each with a runtime and at least one quantization, and neither repeats.
- A model's declared builds never change.
- A build is accepted only for a runtime and quantization its model declares.
- Kourou never checks a file's content against the model's declaration.
- A version holds at most one build per runtime and quantization, an unfinished upload holding its pair until it is stored, cancelled or swept.
- A build is uploaded only under a stored version, and an unfinished one is neither listed nor fetchable.
- Organisation, service account, model and version names are 1 to 64 characters, with no control character or surrounding space, and are never unique.
- A model appears once registered, and an upload never creates one.
- Deleting a model removes its versions, builds, unfinished uploads and tags at once, and their files in the background.
- A model carries one value per tag key, and setting a key again replaces its value.
- A model's used storage counts in full toward each of its tags.
- A tag key is 1 to 63 characters of `a-z`, `0-9`, `.`, `_` or `-`, starting with a letter or digit, a value is 1 to 255 characters other than `.` or `..` with no invisible character, and a model carries at most 20 tags.
- Another organisation's tag answers like a missing one.
- A damaged upload, whose SHA-256 differs from the one declared, is refused with a clear reason.
- Deleting a version removes it and its builds at once, and their files from the storage in the background.
- Deleting a build removes it at once, and its file in the background.
- An unfinished upload is cancelled when the lifetime chosen as it starts ends, and its parts are removed.
- A file over its organisation's size cap is refused, naming the cap.
- A signed link is checked when the upload starts, so a long transfer finishes after the link expires.
- A signed link opens only the file it names.
