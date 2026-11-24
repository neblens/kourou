# API

## Authentication

- Every request except `GET /healthz` and a signed upload link sends `Authorization: Bearer <key>`, the `Bearer` scheme in any case.
- Client routes take a service account key, which is `kou_` followed by 64 hex characters and shown once, when the service account is registered.
- Admin routes (`/admin/...`) take the `ADMIN_KEY` setting.
- A missing, wrong or withdrawn key, a service account key on an admin route, or the admin key on a client route answers `401` with an empty body.

## Errors

- An error body is `{"error": "<reason>"}`.
- `400`: an invalid name, body, size, lifetime, checksum, tag key, tag value, `tag` filter or `Content-Range`, a 21st tag on a model, or a chunk cut short or out of bounds.
- `401`: a refused key, with an empty body.
- `403`: an upload link that is wrong or expired, `{"error": "invalid or expired link"}`.
- `404`: a missing, malformed, deleted or other organisation's ID, a version of another model, or a tag value carried by no model on its storage route.
- `409`: a file already stored, a chunk at the wrong offset naming the next expected byte, or cancelling an upload already stored.
- `410`: an upload cancelled, `{"error": "upload cancelled"}`.
- `413`: a declared file size over the organisation's cap, or a JSON body over 4 KiB, naming the cap.
- `422`: a file whose SHA-256 does not match the one given for it, refused as damaged and naming the file.
- `500`: `{"error": "internal error"}`, with no detail.
- `503`: too many uploads in progress, with `Retry-After` in seconds.

## Names

- Organisation, service account, model and version names are 1 to 64 characters, with no control character or surrounding space.
- Names are never unique, and a resource is found by its ID.

## Client routes

| Route | Result |
| ----- | ------ |
| `POST /models` | Takes `{"name": "..."}`, registers a model and answers `201` with `id`, `name`, `created_at` and `tags` as `{}`. |
| `GET /models` | Every registered model's `id`, `name`, `created_at` and `tags`, by name, or only those carrying one tag with `?tag=<key>=<value>`, see Tags. |
| `DELETE /models/{model_id}` | Deletes the model with its versions, unfinished uploads and tags and answers `204`, see Deletion. |
| `PUT /models/{model_id}/tags/{key}` | Takes `{"value": "..."}`, sets or replaces the tag and answers `204`, see Tags. |
| `DELETE /models/{model_id}/tags/{key}` | Removes the tag and answers `204`, also when the model lacks it. |
| `GET /tags/{key}/storage` | The used storage of each value of the key, see Tags. |
| `GET /tags/{key}/{value}/storage` | The used storage of one tag and of each model carrying it, see Tags. |
| `GET /models/{model_id}/versions` | Each stored version's `id`, `name`, `config_size`, `config_sha256`, `weights_size`, `weights_sha256` and `created_at`, or `[]` for a model with none. |
| `POST /models/{model_id}/versions` | Creates a version and answers `201` with its upload links, see Upload. |
| `PUT /models/{model_id}/versions/{version_id}/{config\|weights}` | Sends one chunk of a file through a signed upload link, with no key, see Upload. |
| `GET /models/{model_id}/versions/{version_id}/upload` | The upload's state and progress, with fresh links, see Upload. |
| `DELETE /models/{model_id}/versions/{version_id}/upload` | Cancels the upload and answers `204`, see Upload. |
| `GET /models/{model_id}/versions/{version_id}/{config\|weights}` | Streams the file, with `Content-Length` and `Kourou-Sha256`. |
| `HEAD /models/{model_id}/versions/{version_id}/{config\|weights}` | The same headers, with no body. |
| `DELETE /models/{model_id}/versions/{version_id}` | Answers `204`, the version answers `404` afterwards, and its files leave the storage in the background. |

### Upload

- A model must be registered first, since an upload never creates one.
- `POST /models/{model_id}/versions` takes `{"name", "config_sha256", "weights_sha256", "config_size", "weights_size"}`, each checksum being 64 hex characters and each size at least 1 byte.
- It also takes an optional `upload_lifetime` in seconds, from 3600 to 2592000 and `86400` by default, and a value out of bounds answers `400` naming them.
- It answers `201` with `id`, `config_url`, `weights_url`, `expires_at` and `upload_expires_at`.
- A declared size over the organisation's cap answers `413`, naming the file and the cap.
- The caps are `MAX_CONFIG_SIZE` and `MAX_WEIGHTS_SIZE` unless the operator sets them for the organisation, see Admin routes.
- The URLs are relative to the API, signed, and valid for one hour.
- Each file is sent with `PUT` in chunks to its URL, which carries `expires` and `signature` and needs no `Authorization` header.
- A chunk carries `Content-Range: bytes start-end/total`, where `total` is the declared size and `Content-Length` equals the range length.
- Chunks follow in order, and a `start` other than the next expected byte answers `409` naming it.
- A chunk that is not the last is at least 5 MiB or `ceil(total/9999)` bytes if larger, and no chunk exceeds 5 GiB, else `400` naming the bounds.
- A chunk that is not the last answers `204` with `Range: bytes=0-N`, the bytes received.
- The last chunk of a file answers `204` once the file is stored, or `201` with the version when it stores the last file.
- A link is checked when a `PUT` starts, so a long upload finishes after it expires.
- A file already stored answers `409`, before the body is read.
- A checksum mismatch on the last chunk answers `422`, and the file restarts from byte 0 on the same link.
- Sending one chunk twice at once with different bytes also ends in that `422` and restart.
- A refused chunk leaves no stored file.
- A `PUT` whose body sends nothing for a minute is cut off, and the upload resumes from the last chunk received.
- `GET .../upload` answers `id`, `state` (`uploading` or `stored`), `upload_expires_at`, `config` and `weights` each with `size` and `received`, and fresh `config_url`, `weights_url` and `expires_at`.
- A client resumes by asking `GET .../upload` and sending from each file's `received`.
- A file whose bytes all arrived but whose last chunk answered `500` is stored by sending that chunk again or by `GET .../upload`, without resending the bytes.
- `DELETE .../upload` cancels the upload, so its received chunks and any stored file of the version stop counting at once and leave the storage in the background within seconds, answering `409` once the version is stored.
- A cancelled upload answers `410` on `GET`, `DELETE` and `PUT`, and nothing is stored, even when its last chunk was completing.
- An upload not finished at `upload_expires_at` answers `410` from then on, and a sweep every 10 minutes cancels it, its chunks then leaving the storage in the background.
- A version is listed and fetchable only once both files are stored.
- The API checks the checksums only, not the safetensors structure or the architecture.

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
- A model's used storage is its stored config and weights files plus the bytes received of its unfinished uploads.
- Totals are summed per request, never stored.

### Deletion

- `DELETE /models/{model_id}` removes the model from every route and storage total at once, and it answers `404` afterwards.
- Its files leave the storage in the background within seconds, retried until they are gone.
- A chunk, cancel or upload start on the model during or after its deletion answers `404`.
- Deletion is final, and a model registered with the same name gets a new ID with no versions or tags.

## Admin routes

| Route | Result |
| ----- | ------ |
| `POST /admin/organisations` | Takes `{"name": "..."}` and answers `201` with the organisation. |
| `GET /admin/organisations` | The organisations. |
| `PATCH /admin/organisations/{org_id}` | Takes `max_config_size` and/or `max_weights_size` and answers `200` with the organisation. |
| `POST /admin/organisations/{org_id}/service-accounts` | Takes `{"name": "..."}`, answers `201` with `id`, `name`, `created_at`, `withdrawn_at` and `key`, or `404` for an unknown organisation. |
| `GET /admin/organisations/{org_id}/service-accounts` | The service accounts, with `withdrawn_at` and never their keys. |
| `DELETE /admin/organisations/{org_id}/service-accounts/{service_account_id}` | Withdraws the service account and answers `204`, its versions staying with the organisation. |

- `{org_id}` is the organisation's ID.
- An organisation carries `max_config_size` and `max_weights_size`, the caps in effect in bytes.
- Each `PATCH` field is a number from 1 MiB to 9,999 times 5 GiB, else `400`, or `null` to fall back to the install default.
- A `PATCH` field left out keeps its value.
- A body with an unknown field or data after the JSON object answers `400`.
