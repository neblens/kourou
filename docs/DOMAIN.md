# Domain model

```mermaid
erDiagram
  ORGANISATION ||--o{ SERVICE_ACCOUNT : registers
  ORGANISATION ||--o{ MODEL : owns
  MODEL ||--o{ VERSION : has
  VERSION ||--o{ BUILD : has
  MODEL ||--o{ TAG : "is labelled by"
  UPLOAD |o--|| BUILD : "stores"
  ORGANISATION ||--o{ SUBSCRIPTION : holds
```

## Concepts

| Concept      | Definition                                                                                                  | Example                                              |
| ------------ | ----------------------------------------------------------------------------------------------------------- | ---------------------------------------------------- |
| Organisation | A company or team using Kourou, owning its service accounts and models, within an optional storage limit and its build size cap (`max_file_size`), which defaults to the install's   | A machine maker, or one of its divisions             |
| Service account | The identity a client uses, registered by the operator in one organisation, with its own key, withdrawn at any time | The training pipeline's account                  |
| Model        | A named trained model, declaring at creation the builds it accepts, each a runtime with its quantizations | A person detector declaring `onnxruntime` in `fp32` and `int8` |
| Model version | A trained iteration of a model, with a label unique in its model, that gathers its builds | The detector's version `1.2.0` |
| Build        | The triplet model version, runtime and quantization, a file with its SHA-256 checked on arrival, produced by an export or uploaded by the team, and only uploaded in this cycle | Version `1.2.0` of the detector for `onnxruntime` in `int8` |
| Tag          | A key with one value set on a model, to group and report on models                                          | `project=acme`                                       |
| Upload       | A build's file sent in byte ranges, resumable until it completes, is cancelled or its lifetime ends, so it is uploading, stored or cancelled | A 4 GB build cut halfway and resumed                 |
| Subscription | An organisation's request to be notified by webhook when a build is stored                                | The platform's webhook endpoint                      |
| Signed link | A link the API signs for one file and a short time, to upload or download a build's file      | A link a device downloads a build with, valid an hour |

## Rules

- A service account sees and changes only its organisation's resources, and another organisation's resource answers like a missing one.
- A request without a valid key is refused, learning nothing about what exists.
- An install starts with one default organisation, so a single company needs no setup.
- Only the admin API creates organisations, sets their storage limits and registers or withdraws service accounts.
- An organisation's used storage counts its builds, the declared size of each unfinished upload not yet expired, and the bytes an expired upload received until the sweep cancels it.
- An organisation's remaining storage is its limit minus its used storage, never below 0.
- An upload that would push an organisation past its storage limit is refused, naming the limit.
- A storage limit of `-1` means unlimited storage, and the default organisation starts at `-1`.
- Every upload notification carries the model's used storage, per build and in total.
- A subscription belongs to an organisation, and every service account of it can create, list and delete its subscriptions.
- An organisation has at most 10 subscriptions.
- A subscription's URL is `https` only.
- A subscription's secret signs its notifications, is shown once when it is created, and changes only by creating the subscription again.
- Every build stored in an organisation is notified at least once, within 24 hours, to each of its subscriptions not at its cap of pending notifications, so a receiver drops duplicates by event id.
- A notification is retried 14 times, each retry twice as far from its event as the previous one, the last a day after it, and dropped if that one fails, and the drop is logged with its organisation, subscription and event.
- A build is stored even when its notifications cannot be enqueued, and the API logs the failure.
- A subscription with 100 notifications pending is paused for new builds until it drains, and other subscriptions are unaffected.
- Deleting a subscription stops its pending notifications.
- A model version is a name with no file, and it gathers builds.
- A build holds one opaque file, with its SHA-256 checked on arrival and its organisation's size cap applied, and Kourou never opens it.
- A build is labelled with a runtime, `onnxruntime`, `litert` or `executorch`, and a quantization, `fp32` by default, `fp16`, `int8` or `int4`.
- A model declares at least one build when registered, each with a runtime and at least one quantization, and neither repeats.
- A model's declared builds never change.
- A build is accepted only for a runtime and quantization its model declares.
- Kourou never checks a file's content against the model's declaration.
- A version holds at most one build per runtime and quantization, an unfinished upload holding its pair until it is stored, cancelled or swept.
- A build is uploaded under an existing version, and an unfinished one is neither listed nor fetchable.
- Organisation and service account names are 1 to 64 characters, with no control character, bidi control (such as an override), zero-width space or surrounding space, and are not unique.
- A model name is trimmed, then 1 to 64 characters of `A-Z`, `a-z`, `0-9`, space, `_` or `-`, with at least one letter or digit.
- A model name is unique in its organisation by its slug: lowercase, each run of spaces, `_` and `-` becoming one `-`, and none at the ends, so `My Model`, `my_model` and `my--model` collide.
- A version name is trimmed, then 1 to 64 characters of `A-Z`, `a-z`, `0-9`, `.` or `-`, and is unique in its model ignoring case, though stored as typed.
- A deleted model or version frees its name.
- A model appears once registered, and an upload never creates one.
- Deleting a model removes its versions, builds, unfinished uploads and tags at once, and their files in the background.
- A model carries one value per tag key, and setting a key again replaces its value.
- A model's used storage counts in full toward each of its tags.
- A tag key is 1 to 63 characters of `a-z`, `0-9`, `.`, `_` or `-`, starting with a letter or digit, a value is 1 to 255 characters other than `.` or `..` with no invisible character, and a model carries at most 20 tags.
- Another organisation's tag answers like a missing one.
- A tag has a storage limit of its own, unlimited by default, set by any service account of the organisation.
- An organisation limits at most 1000 tags.
- A tag limit outlives the last model carrying the tag, and applies again once a model carries it.
- An upload is refused when it would exceed the limit of any tag its model carries, as well as the organisation's.
- Lowering a tag limit below its total deletes nothing and refuses the next upload, and tagging a model is never refused by a limit.
- A damaged upload, whose SHA-256 differs from the one declared, is refused with a clear reason.
- Deleting a version removes it and its builds at once, and their files from the storage in the background.
- Deleting a build removes it at once, and its file in the background.
- An unfinished upload is cancelled when the lifetime chosen as it starts ends, and its parts are removed.
- A build file over its organisation's size cap is refused, naming the cap.
- A signed link is checked when the upload or download starts, so a long transfer finishes after the link expires.
- A signed link opens only the file it names.
- A download link lasts the lifetime its caller chooses, from one minute to a day, an hour by default.
- An upload link never downloads and a download link never uploads.
- A signed link keeps working until it expires, even after its service account is withdrawn.
