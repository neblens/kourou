# Concepts

This page defines Kourou's vocabulary and the why behind each concept. The rules a client or an operator sees are on the [docs site](https://kourou.neblens.com), linked from each section, and tests are written from them.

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

| Concept          | Definition                                                                   | Example                                                        |
| ---------------- | ---------------------------------------------------------------------------- | -------------------------------------------------------------- |
| Organization     | A company or team using Kourou, owning its service accounts and models       | A machine maker, or one of its divisions                       |
| Service account  | The identity a client calls with, holding its own key                        | The training pipeline's account                                |
| Model            | A named trained model, declaring at creation which builds it accepts         | A person detector declaring `onnxruntime` in `fp32` and `int8` |
| Version          | A trained iteration of a model, a label that gathers its builds              | The detector's version `1.2.0`                                 |
| Build            | One file for one version, runtime and quantization                           | Version `1.2.0` of the detector for `onnxruntime` in `int8`    |
| Upload           | A build's file sent in byte ranges, resumable until it completes             | A 4 GB build cut halfway and resumed                           |
| Signed link      | A short-lived URL opening one build's file, to upload or download it         | A link a device downloads a build with, valid an hour          |
| Tag              | A key with one value set on a model, to group models and report on them      | `project=acme`                                                 |
| Idempotency key  | A client-chosen label on a creation, so a retry finds the object made        | A pipeline's run ID sent with each version it creates          |
| Subscription     | An organization's webhook, called when a build is stored or storage is freed | The fleet platform's webhook endpoint                          |
| Storage location | A named S3 bucket an operator declares for the install                       | A client's bucket in its own cloud account                     |

A typical flow: an operator registers a service account for the training pipeline; the pipeline registers a model once, creates a version for each training run, and uploads one build per runtime and quantization; the fleet platform, notified by webhook, mints a signed link for each device that needs the build.

## Organizations and service accounts

An organization is the unit of isolation. Everything a client creates belongs to the organization of the service account it calls with, and Kourou never lets one organization see another's data, not even to confirm that something exists.

An install starts with one `default` organization, so a single company needs no setup. Larger installs, or a hosted offering, create more through the admin API.

See [organizations and service accounts](https://kourou.neblens.com/operate/guides/organizations/organizations-and-service-accounts/), [rotating a key](https://kourou.neblens.com/operate/reference/client/service-accounts/rotate-a-service-account-key/), [withdrawing an account](https://kourou.neblens.com/operate/reference/client/service-accounts/withdraw-a-service-account/) and [admin access](https://kourou.neblens.com/operate/security/admin-access/).

## Models

A model is the long-lived identity of a trained model, such as "Defect detector". It declares the builds it accepts: each runtime it targets, and the quantizations allowed for that runtime. The declaration acts as a contract for everything uploaded later, so a pipeline cannot push a build nobody planned for. It can change later, and deleting a declared build only refuses new uploads of it.

See [models, versions and builds](https://kourou.neblens.com/use/concepts/models-versions-and-builds/) and [create a model](https://kourou.neblens.com/use/reference/api/models/create-a-model/).

## Versions

A version is a label for one trained iteration of a model, such as `1.4.0`. It holds no file of its own: it only gathers the builds made from that iteration.

A version can be [protected](https://kourou.neblens.com/use/reference/api/versions/protect-a-version/), so that something still depending on it cannot lose it. Kourou does not know what depends on a version: the client that pins it, such as a fleet platform tracking releases, protects it and unprotects it only when nothing pins it any more. Protection is a flag, not a counter, so protecting twice and unprotecting once leaves the version unprotected, and each client must decide when it is safe to unprotect.

## Builds

A build is what a device actually runs: one file for one version, in one runtime and quantization. Today builds are uploaded by the team; producing them by export is on the [roadmap](overview.md#roadmap).

Kourou treats the file as opaque and hostile. It checks the SHA-256 the client declared, applies the size cap, and stores the bytes [encrypted](../architecture/security.md#encryption-at-rest), without ever opening the file, see [the security model](../architecture/security.md#hostile-files).

See [start an upload](https://kourou.neblens.com/use/reference/api/builds/start-an-upload/) and the [build file size cap](https://kourou.neblens.com/operate/guides/limits/storage-and-download-limits/#build-file-size-cap).

## Uploads

Build files can be several gigabytes and travel over unreliable networks, so an upload is a resumable session rather than a single request: the client declares the file's size and SHA-256, then sends it in ordered chunks to a signed link. If the connection drops, it asks how far the upload got and continues from there.

See [start an upload](https://kourou.neblens.com/use/reference/api/builds/start-an-upload/) and [send a chunk](https://kourou.neblens.com/use/reference/api/builds/send-a-chunk/).

## Signed links

A signed link lets something without a key, such as a device or a site relay, transfer exactly one file for a short time. A client with a key mints the link and hands it over; the device never learns the key. A build is downloaded only through a link, by a device or by a client with a key.

See [signed links](https://kourou.neblens.com/use/concepts/signed-links/).

## Tags

Tags group models for filtering and for reporting storage: by project, team, site or customer. Each tag can also carry its own storage limit and monthly download limit, which lets an organization share its storage between projects without asking the operator for more organizations.

See [set a tag](https://kourou.neblens.com/use/reference/api/tags/set-a-tag/) and [tag storage limits](https://kourou.neblens.com/operate/guides/limits/storage-and-download-limits/#tag-storage-limits).

## Idempotency keys

A caller that gave up on a slow creation cannot tell whether Kourou finished it, and retrying blindly either fails on the taken name or creates a second object. A client can instead send an idempotency key with a model, version or build creation, and a retry with the same key and the same request finds what the first call made.

A key lives exactly as long as the object it created, rather than expiring after a delay. No sweep has to run, and a client can retry for as long as the object exists, however late.

A model can also be created with its tags, so a client that retries a creation never leaves a model untagged between two calls.

See [retrying a creation](https://kourou.neblens.com/use/reference/api-conventions/#retrying-a-creation).

## Subscriptions and notifications

A subscription lets a client react to storage changes instead of polling for them. The organization registers a URL, and Kourou sends it a signed notification for every change that uses or frees storage: a build stored, a build, version or model deleted, or an upload canceled or expired.

- Each notification carries the model's storage, read when a delivery is attempted rather than when the event is created, so a late retry shows current figures.
- Retries are a count rather than a duration, because the schedule is fixed and most durations would fall between two retries.
- A subscription has a cap on its pending notifications, so a receiver that is down cannot fill the queue.
- Kourou keeps every notification for 30 days, delivered or not, so a receiver that was down or is new can replay them.

See [the events](https://kourou.neblens.com/use/reference/api/subscriptions/events/), which has the schedule and the cap, and [replay notifications](https://kourou.neblens.com/use/reference/api/subscriptions/replay-notifications/).

## Storage locations

A storage location is a named S3 bucket, with a read-write key pair for the services API and a read-only one for the devices API. It exists so that an install can keep some organizations' models in a given region or in a client's own cloud account.

An operator attaches an organization to one location, and its new builds are stored there. Only the files follow: models, versions, tags and everything else stay in the install's database. The attachment is fixed once the organization has a stored build or an unfinished upload, because Kourou never copies files between buckets, and one organization's builds are meant to stay in one place.

The **default location** is the bucket or directory set by the `*_STORAGE_*` and `*_S3_*` settings of each process, where the builds of an organization attached to no named location are stored. It is not declared, and no storage location can take the name `default`, which an operator gives to detach an organization.

See [declare a storage location](https://kourou.neblens.com/operate/guides/storage-locations/declare-a-storage-location/), and [security](../architecture/security.md#storage-location-credentials) for how the credentials are kept.

## Names

Names are what people type and read, so the rules aim to prevent look-alike names and invisible characters while staying permissive. Each creation's reference page on the docs site states them.
