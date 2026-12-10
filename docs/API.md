# API

## Authentication

- Every client request except `GET /healthz`, a signed upload link and a signed download link sends `Authorization: Bearer <key>`, the `Bearer` scheme in any case.
- Client routes take a service account key, which is `kou_` followed by 64 hex characters and shown once, when the service account is registered.
- Admin routes (`/admin/...`) are served only by the admin process, over mutual TLS with a client certificate, and take no key, see Admin routes.
- The API answers `404` on `/admin/...`.
- A missing, wrong or withdrawn key answers `401` with an empty body.

## Errors

- An error body is `{"error": "<reason>"}`.
- `400`: an invalid name, version name, body, declared builds, size, lifetime (including a download link's, `{"error": "invalid lifetime: link lifetime must be 60 to 86400 seconds"}`), checksum, runtime, quantization, build pair the model does not declare, tag key, tag value, tag storage limit, a 1001st tag limit in an organisation, `tag` filter or `Content-Range`, a 21st tag on a model, an invalid subscription URL, an 11th subscription in an organisation, or a chunk cut short or out of bounds.
- `401`: a refused key, with an empty body.
- `403`: an upload or download link that is wrong, expired, for another file or organisation, or of the other kind, `{"error": "invalid or expired link"}`.
- `404`: a missing, malformed, deleted or other organisation's ID, a version of another model, a build of another version or model, a subscription that is missing or another organisation's, an unfinished build when minting a download link, or an unlimited tag value carried by no model on its storage route.
- `409`: a model name already taken in the organisation, a version name already taken in its model, a file already stored, a chunk at the wrong offset naming the next expected byte, cancelling an upload already stored, or a second build with a runtime and quantization its version already has.
- `410`: an upload cancelled, `{"error": "upload cancelled"}`.
- `413`: a declared build size over the organisation's cap, naming the cap, a declared size that does not fit the organisation's storage limit, `{"error": "not enough storage: storage limit of 1000 bytes, 400 left"}`, a declared size that does not fit the storage limit of a tag the model carries, naming the tag, or a JSON body over 4 KiB.
- `416`: a download `Range` out of the file's bounds.
- `422`: a build whose SHA-256 does not match the one given for it, refused as damaged.
- `429`: a client over its rate limit, `{"error": "too many requests, retry later"}`, with `Retry-After` in seconds, see Rate limits.
- `500`: `{"error": "internal error"}`, with no detail.
- `503`: too many uploads in progress, with `Retry-After` in seconds.

## Rate limits

- The API limits each client IP before authentication on every route but `GET /healthz`, to `RATE_LIMIT_IP` (`1200/m` by default), which is the only limit on a signed chunk upload and a signed download.
- It then limits each service account by endpoint tier, each account and tier having its own budget, and answers `429` once one is spent.
- Tiers and their defaults:

| Tier | Default | Routes |
| ---- | ------- | ------ |
| `read` | `600/m` | `GET` models, versions, subscriptions, upload status and the storage routes |
| `write` | `120/m` | `POST`, `PUT` and `DELETE` models, versions, tags, tag storage limits and subscriptions, cancelling an upload and deleting a build |
| `transfer` | `60/m` | `POST .../builds` and `GET .../file` with a key |
| `link` | `300/m` | `POST .../links` |

- A rate `N/P` allows a burst of N requests, then one more every P/N, see [DEPLOYMENT.md](DEPLOYMENT.md#configuration).
- `Retry-After` is the seconds to wait, at least 1.
- IPv6 clients in one /64 share a budget.
- Limits live in memory per instance, so several instances allow that many times the budget.

## Names

- Organisation and service account names are 1 to 64 characters, with no control character, bidi control (such as an override), zero-width space or surrounding space, and are not unique.
- A model name is trimmed of surrounding whitespace, then 1 to 64 characters of `A-Z`, `a-z`, `0-9`, space, `_` or `-`, with at least one letter or digit.
- A model name is unique in its organisation by a slug: lowercase, each run of spaces, `_` and `-` becoming one `-`, none at the ends.
- So `My Model`, `my_model` and `my--model` collide and the second answers `409`, and the slug is never returned.
- A version name is trimmed, then 1 to 64 characters of `A-Z`, `a-z`, `0-9`, `.` or `-`, and is unique in its model ignoring case, else `409`, though stored as typed.
- A deleted model or version frees its name.
- A resource is found by its ID.

## Client routes

- Go programs call these routes through the SDK `client/kourou`, and shells and scripts through the `kourou` CLI over it, see [user/api-go.md](user/api-go.md) and [user/api-cli.md](user/api-cli.md).

| Route | Result |
| ----- | ------ |
| `POST /models` | Takes `{"name": "...", "builds": [...]}`, registers a model and answers `201` with `id`, `name`, `created_at`, `tags` as `{}` and `builds`, see Models. |
| `GET /models` | Every registered model's `id`, `name`, `created_at`, `tags` and `builds`, by name, or only those carrying one tag with `?tag=<key>=<value>`, see Tags. |
| `GET /models/{model_id}` | One model's `id`, `name`, `created_at`, `tags` and `builds`, or `404`. |
| `DELETE /models/{model_id}` | Deletes the model with its versions, builds, unfinished uploads and tags and answers `204`, see Deletion. |
| `PUT /models/{model_id}/tags/{key}` | Takes `{"value": "..."}`, sets or replaces the tag and answers `204`, see Tags. |
| `DELETE /models/{model_id}/tags/{key}` | Removes the tag and answers `204`, also when the model lacks it. |
| `GET /storage` | The organisation's used storage, storage limit and remaining storage, see Storage. |
| `GET /tags/{key}/storage` | The used storage and storage limit of each value of the key, see Tags. |
| `GET /tags/{key}/{value}/storage` | The used storage, storage limit and remaining storage of one tag and the used storage of each model carrying it, see Tags. |
| `PUT /tags/{key}/{value}/storage-limit` | Takes `{"storage_limit": n}` in bytes, or `-1` for unlimited, sets the tag's limit and answers `204`, see Tags. |
| `POST /models/{model_id}/versions` | Takes `{"name": "..."}`, creates a version and answers `201` with `id`, `name` and `created_at`, see Versions. |
| `GET /models/{model_id}/versions` | Each version's `id`, `name` and `created_at`, newest first and without builds, or `[]` for a model with none. |
| `GET /models/{model_id}/versions/{version_id}` | The version's `id`, `name`, `created_at` and `builds`, or `404`, see Versions. |
| `DELETE /models/{model_id}/versions/{version_id}` | Answers `204`, the version answers `404` afterwards, and its builds' files leave the storage in the background. |
| `POST /models/{model_id}/versions/{version_id}/builds` | Creates a build and answers `201` with its upload link, see Builds. |
| `PUT /models/{model_id}/versions/{version_id}/builds/{build_id}/file` | Sends one chunk of the build through a signed upload link, with no key, see Builds. |
| `GET /models/{model_id}/versions/{version_id}/builds/{build_id}/upload` | The build upload's state and progress, with a fresh link, see Builds. |
| `DELETE /models/{model_id}/versions/{version_id}/builds/{build_id}/upload` | Cancels the build upload and answers `204`, see Builds. |
| `POST /models/{model_id}/versions/{version_id}/builds/{build_id}/links` | Takes an optional `{"lifetime": <seconds>}` and answers `201` with a signed download link, see Download. |
| `GET /models/{model_id}/versions/{version_id}/builds/{build_id}/file` | Streams the build, with a key or a signed download link, with `Content-Length` and `Kourou-Sha256`, see Download. |
| `HEAD /models/{model_id}/versions/{version_id}/builds/{build_id}/file` | The same headers, with no body, with a key or a signed download link. |
| `DELETE /models/{model_id}/versions/{version_id}/builds/{build_id}` | Answers `204`, the build answers `404` afterwards, and its file leaves the storage in the background. |
| `POST /subscriptions` | Takes `{"url": "..."}`, subscribes the URL for the organisation and answers `201` with `id`, `url`, `secret` and `created_at`, see Subscriptions. |
| `GET /subscriptions` | The organisation's subscriptions, oldest first, each with `id`, `url` and `created_at` and never the secret. |
| `DELETE /subscriptions/{subscription_id}` | Answers `204` and stops its pending deliveries, or `404`. |

### Models

- `POST /models` takes `{"name", "builds"}`.
- `builds` is a list of `{"runtime", "quantizations"}`, declaring the builds the model accepts.
- `runtime` is one of `onnxruntime`, `litert` or `executorch`, and `quantizations` lists values among `fp32`, `fp16`, `int8` and `int4`.
- A model declares at least one build, each with at least one quantization, and no runtime or quantization twice.
- A refused declaration answers `400` with `{"error": "invalid builds: <reason>"}`, the reason being one of:
  - `at least one build is required`, also when `builds` is missing.
  - `runtime must be one of onnxruntime, litert, executorch`.
  - `each build needs at least one quantization`.
  - `quantization must be one of fp32, fp16, int8, int4`.
  - `runtime onnxruntime is declared twice`, naming the runtime.
  - `quantization int8 is declared twice for onnxruntime`, naming the quantization and the runtime.
- Every model JSON, from create, list and get, carries `builds` as declared.
- Declarations never change after creation.
- `GET /models/{model_id}` answers `404` for a missing, malformed or other organisation's ID, with the same body.
- Kourou never checks a file's content against its declaration.

### Versions

- A version is a name with no file, which gathers builds.
- `POST /models/{model_id}/versions` takes `{"name"}` and answers `201` with `{"id", "name", "created_at"}`, `404` for a model that does not exist, `400` for an invalid name and `409` for a name the model already has, see Names.
- A field other than `name` answers `400` as unknown.
- `GET /models/{model_id}/versions` lists versions newest first, without their builds.
- `GET /models/{model_id}/versions/{version_id}` answers `{"id", "name", "created_at", "builds": [...]}`, with `builds` as `[]` when none is stored.
- `builds` lists each stored build's `id`, `runtime`, `quantization`, `size`, `sha256` and `created_at` in creation order, and never an unfinished one.
- `DELETE /models/{model_id}/versions/{version_id}` deletes the version with its builds and their files, see Deletion.

### Upload

- Only a build carries a file, which Kourou never opens, so any format is accepted, and a model and a version must exist first since an upload never creates them.
- `POST .../builds` takes `{"runtime", "quantization", "sha256", "size"}`, the checksum being 64 hex characters and the size at least 1 byte, see Builds.
- It also takes an optional `upload_lifetime` in seconds, from 3600 to 2592000 and `86400` by default, and a value out of bounds answers `400` naming them.
- An unknown field answers `400`.
- It answers `201` with `id`, `url`, `expires_at` and `upload_expires_at`.
- A declared size over the organisation's cap answers `413`, naming the cap.
- A declared size that, added to the used storage, exceeds the organisation's storage limit answers `413`, see Storage.
- A declared size that exceeds the remaining storage of a tag the model carries answers `413` too, see Tags.
- The cap is `MAX_FILE_SIZE`, which caps a build file, unless the operator sets it for the organisation with `max_file_size`, see Admin routes.
- The URL is relative to the API, signed, and valid for one hour.
- The file is sent with `PUT` in chunks to its URL, `.../builds/{build_id}/file`, which carries `expires` and `signature` and needs no `Authorization` header.
- A chunk carries `Content-Range: bytes start-end/total`, where `total` is the declared size and `Content-Length` equals the range length.
- Chunks follow in order, and a `start` other than the next expected byte answers `409` naming it.
- A chunk that is not the last is at least 5 MiB or `ceil(total/9999)` bytes if larger, and no chunk exceeds 5 GiB, else `400` naming the bounds.
- A chunk that is not the last answers `204` with `Range: bytes=0-N`, the bytes received.
- The last chunk answers `201` with the build once its file is stored.
- A link is checked when a `PUT` starts, so a long upload finishes after it expires.
- A file already stored answers `409`, before the body is read.
- A checksum mismatch on the last chunk answers `422`, and the file restarts from byte 0 on the same link.
- Sending one chunk twice at once with different bytes also ends in that `422` and restart.
- A refused chunk leaves no stored file.
- A `PUT` whose body sends nothing for a minute is cut off, and the upload resumes from the last chunk received.
- `GET .../builds/{build_id}/upload` answers `id`, `state` (`uploading` or `stored`), `upload_expires_at`, `size`, `received`, and a fresh `url` and `expires_at`.
- A client resumes by asking `GET .../upload` and sending from `received`.
- A file whose bytes all arrived but whose last chunk answered `500` is stored by sending that chunk again or by `GET .../upload`, without resending the bytes.
- `DELETE .../builds/{build_id}/upload` cancels the upload, so its received chunks stop counting at once and leave the storage in the background within seconds, answering `409` once the build is stored.
- A cancelled upload answers `410` on `GET`, `DELETE` and `PUT`, and nothing is stored, even when its last chunk was completing.
- An upload not finished at `upload_expires_at` answers `410` from then on, and a sweep every 10 minutes cancels it, its chunks then leaving the storage in the background.
- A build is fetchable once its file is stored.
- A signed link signs the file's path and its expiry, so it opens only the file it names, and another build's answers `403`.

### Download

- `POST .../builds/{build_id}/links` takes an optional `{"lifetime": <seconds>}`, from 60 to 86400 and `3600` by default.
- A lifetime out of bounds answers `400` with `{"error": "invalid lifetime: link lifetime must be 60 to 86400 seconds"}`.
- It answers `201` with `{"url", "expires_at"}`, the URL being relative to the API.
- It answers `404` for a build that is missing, still uploading or another organisation's.
- The URL is `.../builds/{build_id}/file` with `org`, `expires` and `signature` in its query, and `GET` or `HEAD` on it needs no `Authorization` header.
- A site relay uses the same link as a device.
- A download link signs the file's path, the organisation and the expiry, so it opens only that build.
- A link that is expired, altered, for another build or organisation, or an upload link answers `403`, and a download link never opens an upload.
- A link is checked when the request starts, so a long download finishes after it expires.
- A key and a link both accept `Range: bytes=start-end` and answer `206` with `Content-Range`, or `416` out of bounds.
- A request for several ranges gets the whole file with `200`.
- Every answer carries `Accept-Ranges: bytes`, a strong `ETag: "<sha256>"`, `Last-Modified`, `Kourou-Sha256` and `Content-Type: application/octet-stream`.
- A device resumes a dropped download on the same link with `Range` from the bytes it holds.
- A download that accepts no bytes for a minute is cut, and the device resumes it with `Range`.
- A link keeps working until it expires, even after the service account that created it is withdrawn.
- Rotating `LINK_KEY` voids every open link at once.

### Builds

- A build is the triplet version, runtime and quantization, with one opaque file uploaded by the client, which Kourou never opens.
- Builds are only uploaded in this cycle, and exporting one is not built yet.
- `POST .../builds` takes `{"runtime", "quantization", "sha256", "size"}` and the optional `upload_lifetime`, and an unknown field answers `400`.
- `runtime` is required and one of `onnxruntime`, `litert` or `executorch`.
- `quantization` is one of `fp32`, `fp16`, `int8` or `int4`, `fp32` when the field is absent, and an explicit empty string answers `400`.
- The pair must be one the model declares, else `400` with `{"error": "invalid upload: model does not declare onnxruntime with fp16"}`, naming the runtime and quantization.
- A version holds at most one build per runtime and quantization, and a second one answers `409` with `{"error": "a build with this runtime and quantization already exists"}`.
- When the first one is still uploading, that `409` also carries its `build_id`, so a client whose answer to `POST` was lost resumes or cancels it.
- A build still uploading holds its pair until its upload is cancelled or past its lifetime, or its version or model is deleted.
- It answers `201` with `id`, `url`, `expires_at` and `upload_expires_at`.
- It answers `404` when the version is deleted, another model's or another organisation's.
- The upload follows the rules of Upload.
- `DELETE .../builds/{build_id}/upload` answers `204`, `409` once the build is stored and `410` once cancelled.
- Only stored builds are listed in their version or fetchable, so an unfinished one is not.
- A build under another version or model, or a malformed id, answers `404` on every build route.

### Tags

- A key matches `^[a-z0-9][a-z0-9._-]{0,62}$`.
- A value is 1 to 255 characters of valid UTF-8 other than `.` or `..`, with no control character, bidi control, zero-width space or surrounding space.
- A model carries at most 20 tags, and replacing a value at 20 succeeds.
- A 21st key answers `400` with `invalid tag: a model carries at most 20 tags`.
- An invalid key or value answers `400` on every tag route, `GET` and `DELETE` included.
- A value holding `/` is percent-encoded in the path.
- `GET /models?tag=<key>=<value>` splits on the first `=` and lists the models with that exact tag in the same order, or `[]`.
- A `tag` with no `=`, or of only `=`, answers `400`, and only the first `tag` parameter is used.
- `GET /tags/{key}/storage` answers `{"key", "values": [{"value", "used_storage", "storage_limit"}], "untagged"}`, with `values` in database collation order and `[]` for an unused key.
- `values` also lists each limited value no model carries, with `used_storage` 0, since a limit outlives the tag and applies again once a model carries it.
- `untagged` is the used storage of the models without the key, so `values` and `untagged` add up to the organisation's used storage.
- `GET /tags/{key}/{value}/storage` answers `{"key", "value", "used_storage", "storage_limit", "remaining_storage", "models": [{"id", "name", "used_storage"}]}`, the models in `GET /models` order.
- `storage_limit` and `remaining_storage` follow the rules of Storage, `-1` when the tag is unlimited.
- A limited tag carried by no model answers `200` with `used_storage` 0 and `models` as `[]`, and an unlimited one still answers `404`.
- `PUT /tags/{key}/{value}/storage-limit` takes `{"storage_limit": n}`, a number of bytes from 0 or `-1` for unlimited, and answers `204`.
- A tag is unlimited by default, and any service account of the organisation can set its limit.
- An invalid key or value, or a limit under `-1`, answers `400`, as in `{"error": "storage_limit: invalid storage limit: must be -1 for unlimited or at least 0 bytes"}`.
- An organisation limits at most 1000 tags, so a new limit past that answers `400`, while changing or lifting an existing one always works.
- A missing, `null` or non-number `storage_limit` answers `400` with `{"error": "invalid request: storage_limit must be a number of bytes, or -1 for unlimited"}`.
- `POST .../builds` answers `413` before any byte is sent when the declared `size` exceeds the remaining storage of any tag the model carries, naming the tag, as in `{"error": "not enough storage: tag site=lyon has a storage limit of 1000 bytes, 1000 left"}`.
- The organisation's storage limit still applies, and another organisation's tag limit never does.
- Lowering a tag limit below its total deletes nothing and refuses the next upload, and `-1` lifts it.
- Tagging a model is never refused by a limit.
- Two uploads racing for the last free space of a tag cannot both start.
- A model's used storage is its stored builds plus the declared size of its unfinished build uploads not yet expired, and the bytes an expired one received until the sweep cancels it.
- Totals are summed per request, never stored.

### Storage

- `GET /storage` answers `200` with `{"used_storage", "storage_limit", "remaining_storage"}` in bytes, always for the caller's organisation.
- `storage_limit` is `-1` for unlimited, else a number of bytes from 0.
- `remaining_storage` is `storage_limit` minus `used_storage`, never below 0, and `-1` when the limit is unlimited.
- Used storage counts stored builds plus the declared size of each unfinished upload not yet expired, and the bytes an expired upload received until the sweep cancels it.
- `POST .../builds` answers `413` when the used storage plus the declared `size` exceeds the limit, naming the limit and the bytes left, and stores nothing.
- Two uploads racing for the last free space cannot both start.
- Lowering a limit below the used storage deletes nothing and refuses the next upload.
- Cancelling or sweeping an upload and deleting a build, version or model free their space.

### Deletion

- `DELETE /models/{model_id}` removes the model from every route and storage total at once, and it answers `404` afterwards.
- Deleting a version or a model removes its builds and unfinished build uploads at once too.
- Its files leave the storage in the background within seconds, retried until they are gone.
- A chunk, cancel or upload start on the model during or after its deletion answers `404`.
- Deletion is final, and a model registered with the same name gets a new ID with no versions or tags.
- A deleted version frees its name in its model.

### Subscriptions

- A subscription is an `https` URL that Kourou calls with a signed `POST` each time a build is stored in the organisation.
- The URL is absolute, has no credentials and is at most 2048 characters, else `400` with `{"error": "invalid subscription: ..."}`.
- An organisation holds at most 10 subscriptions, and an 11th answers `400` with `{"error": "invalid subscription: an organisation has at most 10 subscriptions"}`.
- `POST /subscriptions` returns `secret`, 64 hex characters, only in its `201` answer, so keep it to verify deliveries.
- `GET /subscriptions` answers `200` with `[{"id", "url", "created_at"}]`, or `[]`.
- `DELETE /subscriptions/{subscription_id}` answers `404` for a missing, malformed or other organisation's ID.
- Creating and deleting count in the `write` tier and listing in the `read` tier.
- A subscription belongs to the organisation and outlives the service account key that created it.
- To change a secret, delete the subscription and create it again.

#### Deliveries

- A build stored, by its last chunk or by `GET .../upload` finishing the store, sends one `POST` to each subscription of the organisation under its cap of pending deliveries.
- The body is the event:

```json
{
  "id": "<uuid v7>",
  "type": "build.stored",
  "created_at": "...",
  "model": {"id": "...", "name": "..."},
  "version": {"id": "...", "name": "..."},
  "build": {"id": "...", "runtime": "...", "quantization": "...", "size": 0, "sha256": "..."},
  "storage": {
    "computed_at": "...",
    "model_used_storage": 0,
    "versions": [{"id": "...", "name": "...", "used_storage": 0, "builds": [{"id": "...", "runtime": "...", "quantization": "...", "size": 0}]}],
    "tags": [{"key": "...", "value": "...", "used_storage": 0, "storage_limit": -1}]
  }
}
```

- `storage.versions` lists the model's versions newest first, and `storage.tags` is `[]` for an untagged model.
- `storage_limit` is `-1` for an unlimited tag.
- Storage counts as in Storage, unfinished uploads included at their declared size, so a tag's `used_storage` equals `GET /tags/{key}/{value}/storage` at `computed_at`.
- The request carries `Content-Type: application/json`, `Kourou-Event-Id` and `Kourou-Signature`.
- `Kourou-Signature` is `t=<unix seconds>,v1=<hex>`, where `v1` is the HMAC-SHA256 of `<t>.<raw body>` keyed with the secret string exactly as returned.
- To verify, recompute the HMAC over the raw bytes received, compare it in constant time, and reject a `t` too far from your clock.
- The signature is made again at each attempt, so `t` changes between retries.
- Any `2xx` answer is a success, and anything else, a redirect included, is a failure, since redirects are not followed.
- An attempt times out after 5 seconds, reads at most 4 KiB of answer headers and 4 KiB of answer body, opens a new connection, uses no proxy, and needs HTTP/1.1, TLS 1.2 or later and a publicly trusted certificate.
- A failed delivery is retried 14 times, the n-th retry 24 h / 2^(14-n) after the event: about 10.5 s, 21 s, 42 s, then doubling to 45 min, 1 h 30, 3 h, 6 h, 12 h and 24 h.
- A delivery whose 14th retry fails is dropped.
- A delivery is made at least once within those 24 hours, so a receiver drops duplicates by `Kourou-Event-Id`, the event `id` being the same for every subscriber.
- A subscription with 100 deliveries pending, failing or waiting for a retry, gets no notification for new builds until it drains, and other subscriptions are unaffected.
- An organisation has at most 2 deliveries in progress at once, so a slow receiver delays only its own organisation.
- A destination on a non-public address (private, loopback, link-local, shared, reserved, multicast, unspecified, or a NAT64 or 6to4 address embedding one) is refused when connecting, unless the operator opens its range with `WEBHOOK_ALLOWED_CIDRS`, see [DEPLOYMENT.md](DEPLOYMENT.md#configuration).

## Admin routes

- The admin process serves them over HTTPS on `ADMIN_PORT`, `3101` by default, see [ADR 0004](adr/0004-admin-process-post-quantum-mtls.md).
- The client presents a certificate with an ML-DSA key, whose chain the server verifies against `ADMIN_CLIENT_CA`, over TLS 1.3 with an ML-KEM key exchange.
- A refused certificate, key exchange or version fails the TLS handshake, with no HTTP status.
- A connection with no peer certificate that reaches a handler answers `401` with an empty body.
- Clients must be Go 1.27 or later for now, since OpenSSL clients such as curl never present an ML-DSA certificate.
- The admin port has no `/healthz`.
- A client certificate over its budget answers `429` with `Retry-After`, as in Errors, each certificate having its own budget per tier.
- `ADMIN_RATE_LIMIT_READ` (`300/m` by default) covers listing organisations and service accounts, and `ADMIN_RATE_LIMIT_WRITE` (`60/m`) covers creating and patching an organisation and registering and withdrawing a service account.
- The `kouadm` CLI and the Go library `client/admin` call these routes, see [user/admin-cli.md](user/admin-cli.md) and [user/admin-go.md](user/admin-go.md).

| Route | Result |
| ----- | ------ |
| `POST /admin/organisations` | Takes `{"name": "..."}` and answers `201` with the organisation. |
| `GET /admin/organisations` | The organisations. |
| `PATCH /admin/organisations/{org_id}` | Takes `max_file_size` and `storage_limit` and answers `200` with the organisation. |
| `POST /admin/organisations/{org_id}/service-accounts` | Takes `{"name": "..."}`, answers `201` with `id`, `name`, `created_at`, `withdrawn_at` and `key`, or `404` for an unknown organisation. |
| `GET /admin/organisations/{org_id}/service-accounts` | The service accounts, with `withdrawn_at` and never their keys. |
| `DELETE /admin/organisations/{org_id}/service-accounts/{service_account_id}` | Withdraws the service account and answers `204`, its models staying with the organisation. |

- `{org_id}` is the organisation's ID.
- An organisation carries `max_file_size`, its own cap in bytes on a build file, or `null` when the API's `MAX_FILE_SIZE` applies.
- `max_file_size` is a number from 1 MiB to 9,999 times 5 GiB, else `400`, or `null` to fall back to `MAX_FILE_SIZE`.
- An organisation carries `storage_limit`, in bytes, `-1` for unlimited, which is where every new organisation and the default one start.
- `storage_limit` is `-1` or a number of bytes from 0, else `400`, and a non-number, `null` included, answers `400` too.
- The organisation JSON, from `POST`, `GET` and `PATCH`, is `{"id", "name", "created_at", "max_file_size", "storage_limit", "used_storage"}`, with sizes in bytes and `used_storage` counted as in Storage.
- A `PATCH` field left out keeps its value.
- A body with an unknown field or data after the JSON object answers `400`.
