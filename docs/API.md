# API

## Authentication

- Every client request except `GET /healthz` and a signed upload link sends `Authorization: Bearer <key>`, the `Bearer` scheme in any case.
- Client routes take a service account key, which is `kou_` followed by 64 hex characters and shown once, when the service account is registered.
- Admin routes (`/admin/...`) are served only by the admin process, over mutual TLS with a client certificate, and take no key, see Admin routes.
- The API answers `404` on `/admin/...`.
- A missing, wrong or withdrawn key answers `401` with an empty body.

## Errors

- An error body is `{"error": "<reason>"}`.
- `400`: an invalid name, body, size, lifetime, checksum, tag key, tag value, `tag` filter or `Content-Range`, a 21st tag on a model, or a chunk cut short or out of bounds, and for a profile a missing or unsupported runtime, an unsupported quantization or an unknown field.
- `401`: a refused key, with an empty body.
- `403`: an upload link that is wrong or expired, `{"error": "invalid or expired link"}`.
- `404`: a missing, malformed, deleted or other organisation's ID, a version or profile of another model, or a tag value carried by no model on its storage route.
- `409`: an archive already stored, a chunk at the wrong offset naming the next expected byte, cancelling an upload already stored, or a second profile with a runtime and quantization the model already has.
- `410`: an upload cancelled, `{"error": "upload cancelled"}`.
- `413`: a declared archive size over the organisation's cap, or a JSON body over 4 KiB, naming the cap.
- `422`: an archive whose SHA-256 does not match the one given for it, refused as damaged.
- `500`: `{"error": "internal error"}`, with no detail.
- `503`: too many uploads in progress, with `Retry-After` in seconds.

## Names

- Organisation, service account, model, version and profile names are 1 to 64 characters, with no control character or surrounding space.
- Names are never unique, and a resource is found by its ID.

## Client routes

| Route | Result |
| ----- | ------ |
| `POST /models` | Takes `{"name": "..."}`, registers a model and answers `201` with `id`, `name`, `created_at` and `tags` as `{}`. |
| `GET /models` | Every registered model's `id`, `name`, `created_at` and `tags`, by name, or only those carrying one tag with `?tag=<key>=<value>`, see Tags. |
| `DELETE /models/{model_id}` | Deletes the model with its versions, unfinished uploads, tags, profiles and builds and answers `204`, see Deletion. |
| `PUT /models/{model_id}/tags/{key}` | Takes `{"value": "..."}`, sets or replaces the tag and answers `204`, see Tags. |
| `DELETE /models/{model_id}/tags/{key}` | Removes the tag and answers `204`, also when the model lacks it. |
| `GET /tags/{key}/storage` | The used storage of each value of the key, see Tags. |
| `GET /tags/{key}/{value}/storage` | The used storage of one tag and of each model carrying it, see Tags. |
| `GET /models/{model_id}/versions` | Each stored version's `id`, `name`, `size`, `sha256`, `created_at` and `check`, in every check state, or `[]` for a model with none, see Check. |
| `POST /models/{model_id}/versions` | Creates a version and answers `201` with its upload link, see Upload. |
| `PUT /models/{model_id}/versions/{version_id}/archive` | Sends one chunk of the archive through a signed upload link, with no key, see Upload. |
| `GET /models/{model_id}/versions/{version_id}/upload` | The upload's state and progress, with a fresh link, see Upload. |
| `DELETE /models/{model_id}/versions/{version_id}/upload` | Cancels the upload and answers `204`, see Upload. |
| `GET /models/{model_id}/versions/{version_id}/archive` | Streams the archive in any check state, with `Content-Length` and `Kourou-Sha256`. |
| `HEAD /models/{model_id}/versions/{version_id}/archive` | The same headers, with no body. |
| `DELETE /models/{model_id}/versions/{version_id}` | Answers `204`, the version answers `404` afterwards, and its builds are removed at once, and its archive and their files leave the storage in the background. |
| `POST /models/{model_id}/profiles` | Takes `{"name", "runtime", "quantization"?}` and answers `201` with `id`, `name`, `runtime`, `quantization` and `created_at`, see Profiles. |
| `GET /models/{model_id}/profiles` | The model's profiles by name, then creation, or `[]`, see Profiles. |
| `DELETE /models/{model_id}/profiles/{profile_id}` | Removes the profile and answers `204`, see Profiles. |
| `GET /models/{model_id}/versions/{version_id}/builds` | Each build's `id`, `version_id`, `runtime`, `quantization`, `profile_id`, `state`, `size`, `sha256`, `failure_reason` and `created_at`, or `[]`, see Profiles. |

### Upload

- A model must be registered first, since an upload never creates one.
- A version is one tar or tar.gz archive, see Check for what it must hold.
- `POST /models/{model_id}/versions` takes `{"name", "sha256", "size"}`, the checksum being 64 hex characters and the size at least 1 byte.
- It also takes an optional `upload_lifetime` in seconds, from 3600 to 2592000 and `86400` by default, and a value out of bounds answers `400` naming them.
- A field other than these, such as `config_sha256` or `weights_size`, answers `400` as unknown.
- It answers `201` with `id`, `url`, `expires_at` and `upload_expires_at`.
- A declared size over the organisation's cap answers `413`, naming the cap.
- The cap is `MAX_ARCHIVE_SIZE` unless the operator sets it for the organisation, see Admin routes.
- The URL is relative to the API, signed, and valid for one hour.
- The archive is sent with `PUT` in chunks to its URL, which carries `expires` and `signature` and needs no `Authorization` header.
- `PUT .../config` and `PUT .../weights` answer `404`.
- A chunk carries `Content-Range: bytes start-end/total`, where `total` is the declared size and `Content-Length` equals the range length.
- Chunks follow in order, and a `start` other than the next expected byte answers `409` naming it.
- A chunk that is not the last is at least 5 MiB or `ceil(total/9999)` bytes if larger, and no chunk exceeds 5 GiB, else `400` naming the bounds.
- A chunk that is not the last answers `204` with `Range: bytes=0-N`, the bytes received.
- The last chunk answers `201` with the version once the archive is stored, its check `pending`.
- A link is checked when a `PUT` starts, so a long upload finishes after it expires.
- An archive already stored answers `409`, before the body is read.
- A checksum mismatch on the last chunk answers `422`, and the archive restarts from byte 0 on the same link.
- Sending one chunk twice at once with different bytes also ends in that `422` and restart.
- A refused chunk leaves no stored archive.
- A `PUT` whose body sends nothing for a minute is cut off, and the upload resumes from the last chunk received.
- `GET .../upload` answers `id`, `state` (`uploading` or `stored`), `upload_expires_at`, `size`, `received`, and a fresh `url` and `expires_at`.
- A client resumes by asking `GET .../upload` and sending from `received`.
- An archive whose bytes all arrived but whose last chunk answered `500` is stored by sending that chunk again or by `GET .../upload`, without resending the bytes.
- `DELETE .../upload` cancels the upload, so its received chunks and any stored archive of the version stop counting at once and leave the storage in the background within seconds, answering `409` once the version is stored.
- A cancelled upload answers `410` on `GET`, `DELETE` and `PUT`, and nothing is stored, even when its last chunk was completing.
- An upload not finished at `upload_expires_at` answers `410` from then on, and a sweep every 10 minutes cancels it, its chunks then leaving the storage in the background.
- A version is listed and fetchable once its archive is stored, whatever its check state.
- Upload errors name the problem with no `config:` or `weights:` prefix.

### Check

- Storing the archive queues a check that runs apart from the request, so the upload answers at once.
- A version's `check` is `{"state", "reason"?}`, with `state` one of `pending`, `accepted` and `refused`, and `reason` set when refused.
- A check goes from `pending` to `accepted` or `refused`, and a verdict is final.
- An archive is refused when it is not a tar or tar.gz or is truncated, holds an unsafe entry (a link, device, FIFO, sparse file, absolute or `..` path, duplicate, or more than 10,000 entries), or holds a pickle file (`.bin`, `.pt`, `.pth`, `.pkl`, `.ckpt`).
- It is also refused without `config.json` (a JSON object of at most 1 MiB) and `model.safetensors`, at its root or under one top folder, or when the safetensors file is malformed.
- A check running past 10 minutes, out of memory or crashing is refused.
- A check that fails for a reason of the install, not the archive, is retried and the version stays `pending`.
- The architecture is not checked, nor the model's inputs and outputs.

### Tags

- A key matches `^[a-z0-9][a-z0-9._-]{0,62}$`.
- A value is 1 to 255 characters of valid UTF-8 other than `.` or `..`, with no control (Cc) or format (Cf) character or surrounding space.
- A model carries at most 20 tags, and replacing a value at 20 succeeds.
- A 21st key answers `400` with `invalid tag: a model carries at most 20 tags`.
- An invalid key or value answers `400` on every tag route, `GET` and `DELETE` included.
- A value holding `/` is percent-encoded in the path.
- `GET /models?tag=<key>=<value>` splits on the first `=` and lists the models with that exact tag in the same order, or `[]`.
- A `tag` with no `=`, or of only `=`, answers `400`, and only the first `tag` parameter is used.
- `GET /tags/{key}/storage` answers `{"key", "values": [{"value", "used_storage"}], "untagged"}`, with `values` in database collation order and `[]` for an unused key.
- `untagged` is the used storage of the models without the key, so `values` and `untagged` add up to the organisation's used storage.
- `GET /tags/{key}/{value}/storage` answers `{"key", "value", "used_storage", "models": [{"id", "name", "used_storage"}]}`, the models in `GET /models` order.
- A model's used storage is its stored archives and builds plus the bytes received of its unfinished uploads.
- Totals are summed per request, never stored.

### Profiles

- `runtime` is `onnxruntime` for now, and is required.
- `quantization` is `fp32` for now, and the default.
- An unsupported `runtime` or `quantization`, a missing `runtime`, an invalid `name` or an unknown field answers `400`.
- A model carries at most one profile per runtime and quantization pair, and a second one answers `409`.
- When a version's check accepts it, one `pending` build per profile of its model is created, and one `export-model` job is queued per build, in the same transaction.
- A refused version gets no build.
- A profile applies only to versions accepted after it is set, with no backfill.
- A build's `state` is `pending`, then `ready` or `failed`, final once set.
- Only a `ready` build has its `size` and `sha256`, and only a `failed` one has a `failure_reason`, each absent otherwise.
- Removing a profile keeps its builds, with `profile_id` set to `null`.
- Another model's profile or version, or a malformed ID, answers `404`.

### Deletion

- `DELETE /models/{model_id}` removes the model from every route and storage total at once, and it answers `404` afterwards.
- It also removes the model's profiles and builds, and the builds' files leave the storage in the background.
- Its files leave the storage in the background within seconds, retried until they are gone.
- A chunk, cancel or upload start on the model during or after its deletion answers `404`.
- Deletion is final, and a model registered with the same name gets a new ID with no versions or tags.

## Admin routes

- The admin process serves them over HTTPS on `ADMIN_PORT`, `3101` by default, see [ADR 0004](adr/0004-admin-process-post-quantum-mtls.md).
- The client presents a certificate with an ML-DSA key, whose chain the server verifies against `ADMIN_CLIENT_CA`, over TLS 1.3 with an ML-KEM key exchange.
- A refused certificate, key exchange or version fails the TLS handshake, with no HTTP status.
- A connection with no peer certificate that reaches a handler answers `401` with an empty body.
- Clients must be Go 1.27 or later or rustls-based for now, since OpenSSL clients such as curl never present an ML-DSA certificate.
- The admin port has no `/healthz`.
- The `kouadm` CLI and the Rust library `kourou-admin` (`client/admin`) call these routes, see [ARCHITECTURE.md](ARCHITECTURE.md).

| Route | Result |
| ----- | ------ |
| `POST /admin/organisations` | Takes `{"name": "..."}` and answers `201` with the organisation. |
| `GET /admin/organisations` | The organisations. |
| `PATCH /admin/organisations/{org_id}` | Takes `max_archive_size` and answers `200` with the organisation. |
| `POST /admin/organisations/{org_id}/service-accounts` | Takes `{"name": "..."}`, answers `201` with `id`, `name`, `created_at`, `withdrawn_at` and `key`, or `404` for an unknown organisation. |
| `GET /admin/organisations/{org_id}/service-accounts` | The service accounts, with `withdrawn_at` and never their keys. |
| `DELETE /admin/organisations/{org_id}/service-accounts/{service_account_id}` | Withdraws the service account and answers `204`, its versions staying with the organisation. |

- `{org_id}` is the organisation's ID.
- An organisation carries `max_archive_size`, its own cap in bytes, or `null` when the API's `MAX_ARCHIVE_SIZE` applies.
- `max_archive_size` is a number from 1 MiB to 9,999 times 5 GiB, else `400`, or `null` to fall back to `MAX_ARCHIVE_SIZE`.
- A `PATCH` field left out keeps its value.
- A body with an unknown field or data after the JSON object answers `400`.
