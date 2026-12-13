# Concepts

This page defines the vocabulary used across Kourou and the business rules attached to each concept. It is the owner of those rules: the API reference, the client docs and the code all follow what is written here, so change a rule here first.

```mermaid
erDiagram
  ORGANIZATION ||--o{ SERVICE_ACCOUNT : registers
  ORGANIZATION ||--o{ MODEL : owns
  MODEL ||--o{ VERSION : has
  VERSION ||--o{ BUILD : has
  MODEL ||--o{ TAG : "is labelled by"
  UPLOAD |o--|| BUILD : "stores"
  ORGANIZATION ||--o{ SUBSCRIPTION : holds
```

## At a glance

| Concept         | Definition                                                              | Example                                                        |
| --------------- | ----------------------------------------------------------------------- | -------------------------------------------------------------- |
| Organization    | A company or team using Kourou, owning its service accounts and models  | A machine maker, or one of its divisions                       |
| Service account | The identity a client calls with, holding its own key                   | The training pipeline's account                                |
| Model           | A named trained model, declaring at creation which builds it accepts    | A person detector declaring `onnxruntime` in `fp32` and `int8` |
| Version         | A trained iteration of a model, a label that gathers its builds         | The detector's version `1.2.0`                                 |
| Build           | One file for one version, runtime and quantization                      | Version `1.2.0` of the detector for `onnxruntime` in `int8`    |
| Upload          | A build's file sent in byte ranges, resumable until it completes        | A 4 GB build cut halfway and resumed                           |
| Signed link     | A short-lived URL opening one build's file, to upload or download it    | A link a device downloads a build with, valid an hour          |
| Tag             | A key with one value set on a model, to group models and report on them | `project=acme`                                                 |
| Subscription    | An organization's webhook, called each time a build is stored           | The fleet platform's webhook endpoint                          |

A typical flow: an operator registers a service account for the training pipeline; the pipeline registers a model once, creates a version for each training run, and uploads one build per runtime and quantization; the fleet platform, notified by webhook, mints a signed link for each device that needs the build.

## Organizations and service accounts

An organization is the unit of isolation. Everything a client creates belongs to the organization of the service account it calls with, and Kourou never lets one organization see another's data, not even to confirm that something exists.

An install starts with one `default` organization, so a single company needs no setup. Larger installs, or a hosted offering, create more through the admin API, which is the only way to create organizations, set their limits, and register, rotate or withdraw service accounts.

- A service account sees and changes only its organization's resources, and another organization's resource answers like a missing one.
- A request without a valid key is refused, learning nothing about what exists.
- A service account's key is shown once, when it is registered or rotated.
- An operator rotates a service account's key in place: the account, its ID, what it created and the links it minted all stay, since a link is bound to the account and not to the key.
- The old key keeps working for a grace of 0 to 7 days, 1 hour by default, and a grace of 0 refuses it at once, for a leaked key.
- At most two keys work: rotating again during a grace refuses the oldest key at once.
- A service account can be withdrawn at any time: its keys are refused from then on, it cannot be rotated, and what it created stays with the organization.
- An operator's certificate lasts one year by default, and the operator renews it before then, keeping the same name.
- Renewal is self-only: an operator renews only their own certificate, which stops working at once, so no other operator can swap it and a stolen one cannot outlive the renewal.
- Renewal swaps the certificate atomically, so the name never has zero or two working certificates.
- Kourou warns from 30 days before a certificate expires and refuses an expired one.
- Organizations are never deleted.

## Models

A model is the long-lived identity of a trained model, such as "Defect detector". When it is registered, it declares the builds it accepts: each runtime it targets, and the quantizations allowed for that runtime. The declaration acts as a contract for everything uploaded later, so a pipeline cannot push a build nobody planned for.

- A model declares at least one build when registered, each with a runtime and at least one quantization, and neither repeats.
- The runtimes are `onnxruntime`, `litert` and `executorch`.
- The quantizations are `fp32` (the default), `fp16`, `int8` and `int4`.
- A model's declared builds can be added to and never removed.
- Adding runtimes or quantizations keeps the existing ones in place, and adding a build already declared changes nothing, so a client can retry.
- A model appears once registered, and an upload never creates one.
- Kourou never checks a file's content against the model's declaration.

## Versions

A version is a label for one trained iteration of a model, such as `1.4.0`. It holds no file of its own: it only gathers the builds made from that iteration.

- A version holds at most one build per runtime and quantization.

## Builds

A build is what a device actually runs: one file for one version, in one runtime and quantization. Today builds are uploaded by the team; producing them by export is on the [roadmap](overview.md#roadmap).

Kourou treats the file as opaque and hostile. It checks the SHA-256 the client declared, applies the size cap, and stores the bytes as they are, without ever opening them, see [the security model](../architecture/security.md#hostile-files).

- A build is accepted only for a runtime and quantization its model declares.
- A build is uploaded under an existing version.
- A build file over its organization's size cap is refused, naming the cap.
- The size cap is the install's `API_MAX_FILE_SIZE`, 2 GiB by default, unless the operator sets one for the organization with `kouadm limits set <org_id> --file-size`, see [configuration](../reference/configuration.md) and [clients](../reference/clients.md).

## Uploads

Build files can be several gigabytes and travel over unreliable networks, so an upload is a resumable session rather than a single request. The client declares the file's size and SHA-256, receives a signed upload link, and sends the file in ordered chunks. If the connection drops, it asks how far the upload got and continues from there.

An upload is in one of three states: uploading, stored or canceled.

- An unfinished build is neither listed nor fetchable.
- An unfinished upload holds its runtime and quantization pair in its version until it is stored, canceled or swept.
- A damaged upload, whose SHA-256 differs from the one declared, is refused with a clear reason.
- An upload stays resumable for the lifetime chosen as it starts, from 1 hour to 30 days, 24 hours by default.
- An unfinished upload is canceled when the lifetime chosen as it starts ends, and its parts are removed.
- An upload link lasts one hour, and asking for the upload's state returns a fresh one.
- A chunk is at least 5 MiB except the last, and at most 5 GiB.
- A build receives one chunk at a time, and a second one is refused until the first ends.
- A chunk has a maximum duration of 1 minute plus its length at 64 KiB/s (about 18 minutes for 64 MiB, 69 for 256 MiB): a chunk still running then is cut, its build is freed, and the upload resumes from the expected byte.
- A chunk whose bytes fall behind 64 KiB/s after its first minute is cut the same way, whatever length it declares.
- The chunk ending a file holds its build until the file is assembled, allowing 1 minute plus the file's size at 16 MiB/s.
- A service account has a chunk budget, counted after its upload link verifies, so a forged or expired link spends nothing, and parallel builds of one account share it.

## Signed links

A signed link lets something without a key, such as a device or a site relay, transfer exactly one file for a short time. The API signs the file's path, the service account that minted it and an expiry, so the link cannot be altered or reused for another file. A client with a key mints the link and hands it over; the device never learns the key. A build is downloaded only through a link, by a device or by a client with a key.

- A signed link opens only the file it names.
- A signed link is bound to the service account that minted it.
- An upload link never downloads and a download link never uploads.
- A download link lasts the lifetime its caller chooses, from one minute to a day, an hour by default.
- A signed link is checked when the upload or download starts, so a long transfer finishes after the link expires.
- A signed link is refused once its service account is withdrawn, though a transfer already running finishes.

## Tags

Tags group models for filtering and for reporting storage: by project, team, site or customer.

Each tag can also carry its own storage limit, which lets an organization share its storage between projects without asking the operator for more organizations.

- A model carries one value per tag key, so setting `team=vision` replaces any earlier `team` value.
- A model carries at most 20 tags.
- A tag key matches `^[a-z0-9][a-z0-9._-]{0,62}$`: 1 to 63 characters of `a-z`, `0-9`, `.`, `_` or `-`, starting with a letter or digit.
- A tag value is 1 to 255 characters of valid UTF-8 other than `.` or `..`, with no control character, bidi control, zero-width space or surrounding space.
- A model's used storage counts in full toward each of its tags.
- A tag has a storage limit of its own, unlimited by default, set by any service account of the organization.
- An organization limits at most 1000 tags.
- A tag limit outlives the last model carrying the tag, and applies again once a model carries it.
- Tagging a model is never refused by a limit.

## Storage and limits

Each organization can be given a storage limit by the operator, and each tag by the organization itself. Kourou checks limits when an upload starts, using the size the client declares, so a client learns before sending a single byte that the file will not fit.

Used storage therefore counts space that is promised as well as space that is filled:

- An organization's used storage counts its builds, the declared size of each unfinished upload not yet expired, and the bytes an expired upload received until the sweep cancels it.
- A model's used storage counts the same way, over its own builds and uploads.
- Remaining storage is the limit minus the used storage, never below 0.
- A storage limit of `-1` means unlimited, and every organization, the default one included, starts at `-1`.
- An upload that would push an organization past its storage limit is refused, naming the limit.
- An upload is also refused when it would exceed the limit of any tag its model carries.
- Lowering a limit below what is used deletes nothing, and refuses the next upload.
- Canceling or sweeping an upload, and deleting a build, version or model, free their space at once.

## Download usage and limits

Each organization can also be given a monthly download limit by the operator, so one organization cannot consume the bandwidth of the install. Unlike storage, it counts bytes actually sent, and a limit is checked when a download starts.

- An organization's downloaded bytes are counted per UTC calendar month, and a byte belongs to the month in which it is written.
- Every body byte written for a build counts, whether the download is a full `200` or a ranged `206`, and whether it uses a key or a signed link.
- Error bodies, `HEAD`, `304`, `412` and `416` count nothing.
- A connection cut mid-file counts the bytes the API wrote to it, which can exceed what the device received by what the network buffers held at the cut.
- A download limit of `-1` means unlimited, `0` refuses every download, and every organization, the default one included, starts at `-1`.
- A new download request, a `Range` resume included, is refused when the month's downloaded bytes have reached the limit, before the file is opened.
- `HEAD`, and any `GET` answered without a body (`304`, `412` or `416`), are never refused; only a request that would send bytes is checked.
- A download already streaming finishes even past the limit, so the month's total can exceed it.
- Totals are counted in memory and saved to the database every few seconds, so what an operator reads lags, and a crash loses at most that delay's worth of bytes.
- The limit check adds the bytes this replica has not saved yet to the saved total, so only downloads started at the same instant, or on another replica within that delay, can overshoot the limit.
- Several API replicas add to the same total.
- A save that fails after it may have reached the database drops its bytes and logs them as possibly lost, so a total can undercount but never counts a byte twice.
- Lowering a limit below what is downloaded refuses the next download, and a new month starts from 0.
- The refusal is a `429` whose `Retry-After` is the time until the next UTC month, see [errors](https://kourou.neblens.com/use/reference/api-conventions/#reading-an-error).

## Subscriptions and notifications

A subscription lets a client react when a build is stored instead of polling for it. The organization registers an `https` URL, and Kourou sends it a signed notification for every build stored in that organization, carrying the model's storage usage so a receiver can track quotas without another call.

Delivery is at least once: a notification can arrive twice, and receivers drop duplicates by event id.

- A subscription belongs to an organization, and every service account of it can create, list and delete its subscriptions.
- An organization has at most 10 subscriptions.
- A subscription's URL is `https` only.
- A subscription's secret signs its notifications, is shown once when it is created, and changes only by creating the subscription again.
- Every upload notification carries the model's used storage in total, and per build for the 100 newest versions only, so its size stays bounded.
- Every build stored is notified at least once, within 24 hours, to each subscription not at its cap of pending notifications.
- A build is stored even when its notifications cannot be enqueued, and the API logs the failure.
- A subscription with 100 notifications pending is paused for new builds until it drains, and other subscriptions are unaffected.
- Deleting a subscription stops its pending notifications.

The wire format, signature and retry schedule are in [the HTTP API reference](https://kourou.neblens.com/use/reference/api/subscriptions/build-stored-event/), and how a dropped notification is logged in [observability](../architecture/overview.md#observability).

## Names

Names are what people type and read, so the rules aim to prevent look-alike names and invisible characters while staying permissive.

- Organization and service account names are 1 to 64 characters, with no control character, bidi control (such as an override), zero-width space or surrounding space, and are not unique.
- A model name is trimmed, then 1 to 64 characters of `A-Z`, `a-z`, `0-9`, space, `_` or `-`, with at least one letter or digit.
- A model name is unique in its organization by its slug: lowercase, each run of spaces, `_` and `-` becoming one `-`, and none at the ends, so `My Model`, `my_model` and `my--model` collide.
- A version name is trimmed, then 1 to 64 characters of `A-Z`, `a-z`, `0-9`, `.` or `-`, and is unique in its model ignoring case, though stored as typed.
- A deleted model or version frees its name.
- Resources are found by their ID, never by name.

## Deletion

Deletion takes effect at once for clients and for storage totals, while the files themselves leave the storage in the background, retried until they are gone. This keeps a delete fast even for a model with many large builds.

- Deleting a model removes its versions, builds, unfinished uploads and tags at once, and their files in the background.
- Deleting a version removes it and its builds at once, and their files in the background.
- Deleting a build removes it at once, and its file in the background.
- Deletion is final: a model registered again with the same name gets a new ID, with no versions or tags.
