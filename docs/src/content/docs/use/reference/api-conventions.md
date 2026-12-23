---
title: API conventions
description: What every Kourou request sends, and how to read what comes back.
---

## Making a request

Send your service account key as a bearer token on every request to the services API:

```http
GET /v1/models
Authorization: Bearer kou_<your key>
```

- Your operator gives you the key once, when they register the service account, so store it as a secret.
- Every path starts with `/v1`, and `GET /healthz` is the only route that needs no key.
- Behind a proxy, your operator maps one prefix to each API, such as `https://apis.example.com/kourou/services`, and you add `/v1/...` after it.
- A key is `kou_` followed by 64 lowercase hex characters.
- A resource is found by the ID that the request creating it returns, never by its name.
- Send and expect JSON, except when you upload a chunk or download a file, which carry the raw bytes.
- Sizes are in bytes, and a limit of `-1` means no limit.
- A signed link carries its own proof, so you send it without a key, and a device never needs one.
- A path or method matching no route answers `404`.
- A JSON request body has a one-minute read deadline, so a client that announces a body and never sends it is disconnected, while a chunk follows the deadlines of [send a chunk](/use/reference/api/builds/send-a-chunk/).

## Reading a list

The model and version lists answer one page at a time, as an object:

```json
{ "items": [], "next": "01a264b4-d9c2-7915-a14d-a916e11471d5" }
```

- `items` is always an array, empty when nothing matches.
- `next` is the key of the page's last item, and is absent on the last page.
- Pass `next` back as `?after=<next>` to get the page that follows, and repeat until a response has no `next`.
- `limit` sets the page size, 100 by default, and a value above 1000 is clamped to 1000.
- A `limit` of `0`, a negative one or one that is not a whole number answers `400`, as does an `after` that is not a lowercase ID.
- An `after` from another organization or of a deleted item is not refused: it continues your own list and reveals nothing.
- Models come in creation order and versions newest first, in every page.
- Subscriptions and tag storage answer every row at once, without pages.
- A list sorted by ID follows the UUIDv7 ID the API stamps from its own clock, so items created within the clock skew of two API replicas may list in a different order than they were created.
- The kourou CLI and the SDKs follow `next` themselves, so `kourou models list`, `client.Models` and `client.models` return every item.

## Reading an error

Every error except `401` and the devices API's `412` comes back as JSON with one sentence you can log or show:

```json
{ "error": "a build with this runtime and quantization already exists" }
```

| Status | When you get it                                                                                                                                                              | What to do                                         |
| ------ | ---------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | -------------------------------------------------- |
| `400`  | A field, name or value breaks a rule                                                                                                                                         | Fix the request using the sentence                 |
| `401`  | Your key is missing, wrong or withdrawn, with an empty body                                                                                                                  | Check the key with your operator                   |
| `403`  | A link is expired, altered, for another file, of the wrong kind or from a withdrawn account, or you sent a key to the devices API without a link                             | Ask for a new link                                 |
| `404`  | The resource does not exist in your organization                                                                                                                             | Check the ID                                       |
| `409`  | The request clashes with the current state, such as a taken name, a chunk at the wrong offset or a chunk sent while another of the build is in progress (`Retry-After`)      | Read the current state, then retry                 |
| `410`  | The upload was canceled or its lifetime ended                                                                                                                                | Start a new upload                                 |
| `413`  | The file is over the size cap, an upload would pass a storage limit, or a JSON body is over 4 KiB, or 64 KiB for [create a model](/use/reference/api/models/create-a-model/) | Send less, or ask your operator for a higher limit |
| `416`  | A download range falls outside the file                                                                                                                                      | Request a range within the file's size             |
| `422`  | The file's SHA-256 does not match the one you declared, or an [idempotency key](#retrying-a-creation) was already used for another request                                   | Send the file again from byte 0, or use a new key  |
| `429`  | You hit a rate limit or a monthly download limit of your organization or of a tag                                                                                            | Wait for `Retry-After` seconds                     |
| `500`  | Kourou failed internally, and the body gives no detail                                                                                                                       | Retry, then report it with the request ID          |
| `503`  | Your organization's storage location cannot be used right now, on an upload or a download                                                                                    | Retry later                                        |

- A resource of another organization looks exactly like a missing one, so a `404` never reveals what others hold.
- Every response except the health check's carries a `traceresponse` header: quote its trace ID as the request ID when you report a problem.

## Retrying a creation

Send an `Idempotency-Key` header on [create a model](/use/reference/api/models/create-a-model/), [create a version](/use/reference/api/versions/create-a-version/) and [start an upload](/use/reference/api/builds/start-an-upload/), so that repeating a call whose answer you lost returns the object the first call created, never a second one.

```http
POST /v1/models
Idempotency-Key: 3f6c1e2a-retry-1
```

- A key is 1 to 255 printable ASCII characters (`0x20` to `0x7E`, so spaces inside are allowed), and is case-sensitive.
- A malformed key answers `400` and creates nothing, while an absent or empty header means no key.
- Every other route ignores the header.
- A key belongs to your organization: any service account of it that repeats the key gets the same object, and two organizations never clash.
- Repeating a key with the same request answers `201` with the object as it is now, with its current tags, declared builds and protected flag, not a copy of the first answer.
- Repeating a key with a different request answers `422` and creates nothing, a different request including another kind of creation, such as a model key reused for a version, or another parent model or version.
- Two requests are the same when their values match once validated: `onnx` equals `onnxruntime`, an unset quantization equals `fp32`, a name equals its form without surrounding spaces (case still counts, so `My Model` and `my model` differ), and absent `tags` equals `{}`.
- The order of declared builds, of quantizations and of tags does not count, nor does the case of a checksum, while `upload_lifetime` does.
- A key lives as long as the object it created, and is forgotten when that object or its parent is deleted: the same call then creates a new object, or answers `409` if its name was taken since.
- A first call that fails with `400`, `404`, `409` or `413` stores no key, so the next call with it runs as a first one.
- A taken name, or a build already held for that runtime and quantization, still answers `409` with or without a key when no key matches.
- Two identical calls sent at once with one key create one object and both answer `201` with its ID.

The `422` body reads `this idempotency key was already used for a different request`, and the `400` body reads `invalid idempotency key: must be 1 to 255 printable ASCII characters`.
The kourou CLI and the SDKs send a key you choose, never one of their own, see [client conventions](/use/reference/client-conventions/#what-the-cli-and-the-sdk-do-for-you).

## Rate limits

Kourou limits requests in two layers, so a flood is cut before it reaches the database and one busy service account cannot slow the others down.

- Each client IP address has a budget, checked before the key, on every route but `GET /healthz`.
- Each service account then has one budget per tier of routes, shared by nothing else, and by every build it uploads in parallel for the chunk tier.
- Over a budget, you get `429` with a `Retry-After` header of at least 1 second.
- The kourou CLI and the SDKs wait out a short `Retry-After` themselves, see [client conventions](/use/reference/client-conventions/#what-the-cli-and-the-sdk-do-for-you).

| Tier     | Routes                                                  | Default budget per service account |
| -------- | ------------------------------------------------------- | ---------------------------------- |
| Read     | Every `GET`: models, versions, upload state, storage    | 600 a minute                       |
| Write    | Create, delete, tag, set a tag limit, subscribe, cancel | 120 a minute                       |
| Transfer | Start a build upload                                    | 60 a minute                        |
| Link     | Mint a download link                                    | 300 a minute                       |
| Chunk    | Send a chunk to a signed upload link                    | 240 a minute                       |

- Each client IP address gets 1200 requests a minute by default, on both the services API and the devices API.
- A chunk counts toward the IP budget, then toward the chunk budget of the service account its link carries, once the link verifies, see [send a chunk](/use/reference/api/builds/send-a-chunk/#chunk-budget).
- Every request to the devices API counts only toward the IP budget, since a link carries no key.
- Clients sharing one IPv6 /64 share one IP budget.
- Your operator can change every budget.
