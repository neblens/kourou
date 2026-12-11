# HTTP API

This page holds the parts of Kourou's HTTP API that the code alone does not explain: the conventions every route follows, the upload and download protocols, webhook deliveries and the admin connection. It is for contributors and for anyone writing a client from scratch. Each route, its request and its response are defined where it is registered, in `server/api/handler.go` and `server/admin/routes.go`, with the request types beside them; the rules behind them are in [concepts](../product/concepts.md).

## Conventions

- Kourou serves two HTTP surfaces on separate ports, the services API for clients with a key and the devices API for downloads through links, see [the architecture overview](../architecture/overview.md#the-big-picture).
- Every route of both surfaces lives under `/v1`, except `GET /healthz`, and a path or a method that matches no route answers `404`.
- A deployment's proxy maps one prefix to each surface and strips only that prefix, such as `/kourou/services` and `/kourou/devices`, so Kourou itself always serves `/v1`.
- Request and response bodies are JSON, except a chunk upload and a file download, which carry the raw bytes.
- Sizes are in bytes, and a storage limit of `-1` means unlimited.
- A resource is found by its ID, which the route that creates it returns.
- `GET /healthz` answers without a key, so a load balancer can probe either surface.

### Authentication

A client authenticates every request with its service account key:

```http
GET /v1/models
Authorization: Bearer kou_<64 hex characters>
```

- Every request to the services API but `GET /healthz` and the signed upload links sends `Authorization: Bearer <key>`, the `Bearer` scheme in any case.
- A key is `kou_` followed by 64 hex characters, shown once, when the operator registers the service account.
- A missing, wrong or withdrawn key answers `401` with an empty body, so a caller without a valid key learns nothing about what exists.
- The API answers `404` on `/admin/...`, which only the admin process serves, see [Admin routes](#admin-routes).

## Errors

An error answers `{"error": "<reason>"}`, a sentence a person can read, except a `401`, whose body is empty. A resource that is missing, malformed, deleted or another organisation's answers the same `404`, so one organisation never learns what another holds, see [security](../architecture/security.md).

| Status | Meaning                                                                                                      |
| ------ | ------------------------------------------------------------------------------------------------------------ |
| `400`  | The request breaks a rule: a name, a field, a bound or a count.                                              |
| `401`  | The key is refused.                                                                                          |
| `403`  | A signed link is wrong, expired, for another file, of the other kind, or from a withdrawn account.           |
| `404`  | The resource does not exist for this organisation.                                                           |
| `409`  | The request conflicts with current state: a name taken, a build already stored, a chunk at the wrong offset. |
| `410`  | The upload was cancelled or outlived its lifetime.                                                           |
| `413`  | A size limit: the build cap, a storage limit, or a JSON body over 4 KiB.                                     |
| `416`  | A download range is out of the file's bounds.                                                                |
| `422`  | The file's SHA-256 does not match the one declared, so it is refused as damaged.                             |
| `429`  | A rate limit or the monthly download limit is spent; `Retry-After` gives the seconds to wait.                |
| `500`  | An internal failure, answered `{"error": "internal error"}` with no detail.                                  |
| `503`  | Too many uploads in progress; `Retry-After` gives the seconds to wait.                                       |

Storage limits are checked when an upload starts, from the size the client declares, so a `413` arrives before a single byte is sent. The monthly download limit is checked when a download starts, see [Downloads](#downloads).

## Rate limits

The API limits requests in two layers, so a flood is cut before it costs a database lookup, and one busy service account cannot starve the others in its organisation.

- First, each client IP is limited before authentication, on every route but `GET /healthz`.
- That IP limit is the only one on a signed chunk upload, and on the devices API, since a link carries no key.
- Then each service account is limited per endpoint tier (read, write, transfer and link), each account and tier with its own budget.
- Over a limit, the API answers `429` with `Retry-After`, at least 1 second.

Budgets, the rate syntax and how the client IP is found behind a proxy are in [configuration.md](configuration.md#rate-limits).

## Uploads

Builds can weigh gigabytes and travel over unstable links, so a client sends the file in ordered chunks to a signed link, and resumes from the last byte the API received rather than starting over. The file goes through the API, never straight to the storage, and Kourou never opens it, so any format is accepted, see [security](../architecture/security.md#hostile-files).

```http
POST /v1/models/{model_id}/versions/{version_id}/builds
Content-Type: application/json

{"runtime": "onnxruntime", "quantization": "int8", "sha256": "<64 hex characters>", "size": 12582912}
```

```json
{
	"id": "...",
	"url": "/v1/models/.../builds/.../file?org=...&account=...&expires=...&signature=...",
	"expires_at": "...",
	"upload_expires_at": "..."
}
```

```http
PUT /v1/models/{model_id}/versions/{version_id}/builds/{build_id}/file?org=...&account=...&expires=...&signature=...
Content-Range: bytes 0-6291455/12582912
Content-Length: 6291456
```

The API answers `204` with `Range: bytes=0-6291455`, the client sends the next chunk, and the last one answers `201` with the stored build.

### Starting

- The client declares the file's `size` and `sha256` up front, so limits and the checksum are known before any byte arrives.
- The answer carries a signed `url`, relative to the services API, with `org`, `account`, `expires` and `signature` in its query, the link being refused once that service account is withdrawn, and `upload_expires_at`, when the whole upload stops being resumable.
- If a build with the same runtime and quantization is still uploading, the `409` carries its `build_id`, so a client whose answer to `POST` was lost resumes or cancels that upload instead of starting another.

### Sending chunks

- Chunks are sent with `PUT` to the signed URL, with no `Authorization` header.
- A chunk carries `Content-Range: bytes start-end/total`, where `total` is the declared size, and `Content-Length` equals the range length.
- Chunks follow in order, and a `start` other than the next expected byte answers `409` naming it.
- A chunk that is not the last is at least 5 MiB, or `ceil(total/9999)` bytes if larger, and no chunk exceeds 5 GiB.
- A chunk that is not the last answers `204` with `Range: bytes=0-N`, the bytes received so far.
- A file already stored answers `409` before the body is read.
- A checksum mismatch on the last chunk answers `422`, and the file restarts from byte 0 on the same link; sending one chunk twice at once with different bytes ends the same way.
- A refused chunk leaves no stored file.
- The link is checked when a `PUT` starts, so a long chunk finishes after the link expires.
- A `PUT` whose body sends nothing for a minute is cut off.

### Resuming

- `GET .../builds/{build_id}/upload` answers the upload's `state` (`uploading` or `stored`), the bytes `received`, and a fresh link.
- A client resumes by asking it and sending from `received`, so a dropped connection, an expired link or a cut `PUT` costs only the chunk in flight.
- A file whose bytes all arrived but whose last chunk answered `500` is stored by sending that chunk again, or by asking `GET .../upload`, without resending the bytes.
- `DELETE .../builds/{build_id}/upload` cancels the upload; a cancelled upload, or one past `upload_expires_at`, answers `410` from then on, and nothing is stored, even when its last chunk was completing.

## Downloads

A device should never hold a permanent key: one leaked device would expose every model. A trusted client mints a [signed link](../product/concepts.md#signed-links) for one build and hands it to the device or site relay, which downloads with no key. Downloads are served only by the devices API, only through links: a client with a key downloads by minting a link too.

```http
POST /v1/models/{model_id}/versions/{version_id}/builds/{build_id}/links
```

```http
GET /v1/models/{model_id}/versions/{version_id}/builds/{build_id}/file?org=...&account=...&expires=...&signature=...
Range: bytes=1048576-
```

- The services API answers the mint with an absolute link on the devices API, built from its `API_DEVICES_URL`.
- A download link carries `org`, `account`, `expires` and `signature` in its query, and `GET` or `HEAD` on it needs no `Authorization` header.
- A download link is 3485 bytes plus the length of that URL, because of its post-quantum signature, so a proxy in front must accept a request line that long.
- The devices API serves `GET` and `HEAD` on that route and `GET /healthz`, and answers `404` to anything else.
- A link that is expired, altered, for another build or organisation, from a withdrawn service account, or an upload link answers `403` with `{"error": "invalid or expired link"}`.
- A request carrying a key and no link answers `403` too, since the devices API never reads a key.
- `Range: bytes=start-end` answers `206` with `Content-Range`, or `416` out of bounds; a request for several ranges gets the whole file with `200`.
- Every answer carries `Content-Length`, `Accept-Ranges: bytes`, a strong `ETag: "<sha256>"`, `Last-Modified`, `Kourou-Sha256` and `Content-Type: application/octet-stream`, so a client checks the bytes it receives.
- A device resumes a dropped download on the same link with `Range` from the bytes it holds.
- The service account is checked on every request, so a download already running finishes, but its `Range` resume is refused.
- A download that accepts no bytes for a minute is cut, and the device resumes it the same way.
- A request over the organisation's [monthly download limit](../product/concepts.md#download-usage-and-limits), a `Range` resume included, answers `429` with `{"error": "monthly download limit reached: limit of N bytes, M downloaded"}` and `Retry-After` set to the seconds until the next UTC month.
- The limit check counts the bytes the devices process has served but not yet saved, so one process never overshoots between saves.
- The Go SDK does not wait that `429` out, since `Retry-After` exceeds its retry cap, see [clients](clients.md#rate-limits-are-waited-out-briefly).
- The refusal body states the limit and the month's total, so any holder of a download link can read them, see [security](../architecture/security.md#signed-links).

## Webhooks

A [subscription](../product/concepts.md#subscriptions-and-notifications) is an `https` URL that Kourou calls each time a build is stored in the organisation. Its `secret`, returned only when the subscription is created, signs every delivery.

### Deliveries

A delivery is one `POST` of one event to one subscription. A build stored, by its last chunk or by `GET .../upload` finishing the store, sends one to each subscription of the organisation under its cap of pending deliveries. The body is the event, which also carries the model's storage, so a receiver can track quotas without a second call:

```json
{
	"id": "<uuid v7>",
	"type": "build.stored",
	"created_at": "...",
	"model": { "id": "...", "name": "..." },
	"version": { "id": "...", "name": "..." },
	"build": {
		"id": "...",
		"runtime": "...",
		"quantization": "...",
		"size": 0,
		"sha256": "..."
	},
	"storage": {
		"computed_at": "...",
		"model_used_storage": 0,
		"versions": [
			{
				"id": "...",
				"name": "...",
				"used_storage": 0,
				"builds": [
					{ "id": "...", "runtime": "...", "quantization": "...", "size": 0 }
				]
			}
		],
		"tags": [
			{ "key": "...", "value": "...", "used_storage": 0, "storage_limit": -1 }
		]
	}
}
```

- `storage.versions` lists the model's versions newest first, and `storage.tags` is `[]` for an untagged model.
- `storage_limit` is `-1` for an unlimited tag.
- Storage counts unfinished uploads at their declared size, as in [storage and limits](../product/concepts.md#storage-and-limits), so a tag's `used_storage` equals `GET /tags/{key}/{value}/storage` at `computed_at`.

#### Verifying a delivery

- The request carries `Content-Type: application/json`, `Kourou-Event-Id` and `Kourou-Signature`.
- `Kourou-Signature` is `t=<unix seconds>,v1=<hex>`, where `v1` is the HMAC-SHA256 of `<t>.<raw body>`, keyed with the secret string exactly as returned.
- To verify, recompute the HMAC over the raw bytes received, compare it in constant time, and reject a `t` too far from your clock.
- The signature is made again at each attempt, so `t` changes between retries.

#### Delivery rules

- Any `2xx` answer is a success, and anything else, a redirect included, is a failure, since redirects are not followed.
- An attempt times out after 5 seconds, reads at most 4 KiB of answer headers and 4 KiB of answer body, opens a new connection, uses no proxy, and needs HTTP/1.1, TLS 1.2 or later and a publicly trusted certificate.
- A failed delivery is retried 14 times, the n-th retry 24 h / 2^(14-n) after the event: about 10.5 s, 21 s, 42 s, then doubling to 45 min, 1 h 30, 3 h, 6 h, 12 h and 24 h.
- A delivery whose 14th retry fails is dropped.
- A delivery is made at least once within those 24 hours, so a receiver drops duplicates by `Kourou-Event-Id`, the event `id` being the same for every subscriber.
- A subscription with 100 deliveries pending, failing or waiting for a retry, gets no notification for new builds until it drains, and other subscriptions are unaffected.
- An organisation has at most 2 deliveries in progress at once, so a slow receiver delays only its own organisation.
- A destination on a non-public address is refused when connecting, unless the operator opens its range with `API_WEBHOOK_ALLOWED_CIDRS`, see [webhooks](../architecture/security.md#webhooks) for the ranges.
- How deliveries are queued and retried is in [the job queue](../architecture/overview.md#job-queue).

## Admin routes

Operators manage organisations, their limits and their service accounts through the admin routes, which the admin process serves on its own port over strict post-quantum mutual TLS. An operator's credential is a client certificate rather than a key, see [the admin API](../architecture/security.md#the-admin-api) and [ADR 0004](../adr/0004-admin-process-post-quantum-mtls.md).

- The client presents a certificate with an ML-DSA key, whose chain the server verifies against `ADMIN_CLIENT_CA`, over TLS 1.3 with an ML-KEM key exchange.
- A refused certificate, key exchange or version fails the TLS handshake, with no HTTP status.
- A connection with no peer certificate that reaches a handler answers `401` with an empty body.
- A client certificate over its budget answers `429` with `Retry-After`, each certificate having its own budget per tier.
- Errors otherwise follow the [conventions above](#errors).
