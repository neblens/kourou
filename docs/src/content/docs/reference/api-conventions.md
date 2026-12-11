---
title: API conventions
description: What every Kourou request sends, and how to read what comes back.
---

This page is for developers writing a client against the services API or downloading from the devices API.
A full reference of every route comes later.

## Making a request

Send your service account key as a bearer token on every request to the services API:

```http
GET /v1/models
Authorization: Bearer kou_<your key>
```

- Your operator gives you the key once, when they register the service account, so store it as a secret.
- Every path starts with `/v1`, and `GET /healthz` is the only route that needs no key.
- Send and expect JSON, except when you upload a chunk or download a file, which carry the raw bytes.
- Sizes are in bytes, and a limit of `-1` means no limit.
- A signed link carries its own proof, so you send it without a key, and a device never needs one.

## Reading an error

Every error except `401` comes back as JSON with one sentence you can log or show:

```json
{ "error": "a build with this runtime and quantization already exists" }
```

| Status | When you get it                                                                                                                                  | What to do                                         |
| ------ | ------------------------------------------------------------------------------------------------------------------------------------------------ | -------------------------------------------------- |
| `400`  | A field, name or value breaks a rule                                                                                                             | Fix the request using the sentence                 |
| `401`  | Your key is missing, wrong or withdrawn, with an empty body                                                                                      | Check the key with your operator                   |
| `403`  | A link is expired, altered, for another file, of the wrong kind or from a withdrawn account, or you sent a key to the devices API without a link | Ask for a new link                                 |
| `404`  | The resource does not exist in your organisation                                                                                                 | Check the ID                                       |
| `409`  | The request clashes with the current state, such as a taken name or a chunk at the wrong offset                                                  | Read the current state, then retry                 |
| `410`  | The upload was cancelled or its lifetime ended                                                                                                   | Start a new upload                                 |
| `413`  | The file is over the size cap, an upload would pass a storage limit, or a JSON body is over 4 KiB                                                | Send less, or ask your operator for a higher limit |
| `416`  | A download range falls outside the file                                                                                                          | Request a range within the file's size             |
| `422`  | The file's SHA-256 does not match the one you declared                                                                                           | Send the file again from byte 0                    |
| `429`  | You hit a rate limit or your organisation's monthly download limit                                                                               | Wait for `Retry-After` seconds                     |
| `500`  | Kourou failed internally, and the body gives no detail                                                                                           | Retry, then report it with the request ID          |
| `503`  | Too many uploads are in progress                                                                                                                 | Wait for `Retry-After` seconds                     |

- A resource of another organisation looks exactly like a missing one, so a `404` never reveals what others hold.
- Every response carries a `traceresponse` header: quote its trace ID as the request ID when you report a problem.
