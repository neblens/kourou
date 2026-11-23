# API

## Authentication

- Every request except `GET /healthz` and a signed upload link sends `Authorization: Bearer <key>`, the `Bearer` scheme in any case.
- Client routes take a service account key, which is `kou_` followed by 64 hex characters and shown once, when the service account is registered.
- Admin routes (`/admin/...`) take the `ADMIN_KEY` setting.
- A missing, wrong or withdrawn key, a service account key on an admin route, or the admin key on a client route answers `401` with an empty body.

## Errors

- An error body is `{"error": "<reason>"}`.
- `400`: an invalid name, body or checksum, or a file cut short.
- `401`: a refused key, with an empty body.
- `403`: an upload link that is wrong or expired, `{"error": "invalid or expired link"}`.
- `404`: a missing, malformed or other organisation's ID, or a version of another model.
- `409`: a file already stored.
- `413`: a file over its size cap, or a JSON body over 4 KiB, naming the cap.
- `422`: a file whose SHA-256 does not match the one given for it, refused as damaged and naming the file.
- `500`: `{"error": "internal error"}`, with no detail.
- `503`: too many uploads in progress, with `Retry-After` in seconds.

## Names

- Organisation, service account, model and version names are 1 to 64 characters, with no control character or surrounding space.
- Names are never unique, and a resource is found by its ID.

## Client routes

| Route | Result |
| ----- | ------ |
| `POST /models` | Takes `{"name": "..."}`, registers a model and answers `201` with `id`, `name` and `created_at`. |
| `GET /models` | Every registered model's `id`, `name` and `created_at`, by name. |
| `GET /models/{model_id}/versions` | Each stored version's `id`, `name`, `config_size`, `config_sha256`, `weights_size`, `weights_sha256` and `created_at`, or `[]` for a model with none. |
| `POST /models/{model_id}/versions` | Creates a version and answers `201` with its upload links, see Upload. |
| `PUT /models/{model_id}/versions/{version_id}/{config\|weights}` | Stores one file through a signed upload link, with no key, see Upload. |
| `GET /models/{model_id}/versions/{version_id}/{config\|weights}` | Streams the file, with `Content-Length` and `Kourou-Sha256`. |
| `HEAD /models/{model_id}/versions/{version_id}/{config\|weights}` | The same headers, with no body. |
| `DELETE /models/{model_id}/versions/{version_id}` | Answers `204`, and the version answers `404` afterwards. |

### Upload

- A model must be registered first, since an upload never creates one.
- `POST /models/{model_id}/versions` takes `{"name", "config_sha256", "weights_sha256"}`, each checksum being 64 hex characters.
- It answers `201` with `id`, `config_url`, `weights_url` and `expires_at`.
- The URLs are relative to the API, signed, and valid for one hour.
- Each file is sent with `PUT` as the raw body to its URL, which carries `expires` and `signature` and needs no `Authorization` header.
- A link is checked when the `PUT` starts, so a long upload finishes after it expires.
- A `PUT` answers `204` once its file is stored, or `201` with the version when it stores the last file.
- A file already stored answers `409`, before the body is read.
- A checksum mismatch answers `422`, and the file can be sent again on the same link.
- `config` is capped at 1 MiB and `weights` at 2 GiB.
- A refused `PUT` leaves no stored file.
- A `PUT` whose body sends nothing for a minute is cut off.
- A version is listed and fetchable only once both files are stored.
- The API checks the checksums only, not the safetensors structure or the architecture.

## Admin routes

| Route | Result |
| ----- | ------ |
| `POST /admin/organisations` | Takes `{"name": "..."}` and answers `201` with the organisation. |
| `GET /admin/organisations` | The organisations. |
| `POST /admin/organisations/{org_id}/service-accounts` | Takes `{"name": "..."}`, answers `201` with `id`, `name`, `created_at`, `withdrawn_at` and `key`, or `404` for an unknown organisation. |
| `GET /admin/organisations/{org_id}/service-accounts` | The service accounts, with `withdrawn_at` and never their keys. |
| `DELETE /admin/organisations/{org_id}/service-accounts/{service_account_id}` | Withdraws the service account and answers `204`, its versions staying with the organisation. |

- `{org_id}` is the organisation's ID.
- A body with an unknown field or data after the JSON object answers `400`.
