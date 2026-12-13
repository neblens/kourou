# HTTP API

This page is for contributors changing Kourou's HTTP surfaces. The contract clients rely on is published on the docs site, and this page keeps only what a contributor needs on top: where the routes live, the rules that hold across them, and the admin connection, which operators reach through `kouadm` alone.

## Where the contract lives

The docs site owns the client contract, and a change to a route updates its page in the same change:

- [API conventions](https://kourou.neblens.com/use/reference/api-conventions/): authentication, errors and rate limits.
- [The API reference](https://kourou.neblens.com/use/reference/api/builds/start-an-upload/): one page per route, with the upload protocol under builds, signed downloads under [download a build](https://kourou.neblens.com/use/reference/api/builds/download-a-build/), and webhook format, signature and delivery rules under [the build stored event](https://kourou.neblens.com/use/reference/api/subscriptions/build-stored-event/).

Each route, its request and its response are defined where it is registered, in `server/api/handler.go`, `server/devices/handler.go` and `server/admin/routes.go`, with the request types beside them; the business rules behind them are in [concepts](../product/concepts.md).

## Rules across routes

- A path or a method that matches no route answers `404`, and the API answers `404` on `/admin/...`, which only the admin process serves.
- Another organization's resource answers the same `404` as a missing one, see [security](../architecture/security.md).
- A build receives one chunk at a time, see [chunks](../architecture/security.md#chunks): a second chunk answers `409` with `Retry-After`, and the wrong-offset `409` never carries that header, so an SDK tells them apart by the header and a curl user by the message.
- A canceled upload stores nothing, even when its last chunk was completing: the API deletes the assembled file and answers `410`.
- Every request body on the three processes has a one-minute read deadline, so a client announcing a body and never sending it is disconnected.
- The monthly download limit check adds the bytes the devices process has served but not yet saved, so one process never overshoots between saves.
- The model, version, organization, service account and operator lists answer pages, as [reading a list](https://kourou.neblens.com/use/reference/api-conventions/#reading-a-list) publishes, while subscriptions, tag storage and `/admin/usage` still answer every row at once.
- A page is a keyset scan, never an offset, so a deep page costs the same as the first and a concurrent insert never shifts it.
- The four id-keyed lists sort on the UUIDv7 id the API stamps from its own clock, so items created within the clock skew of two API replicas may list in a different order than they were committed, which is accepted.
- Operators sort on creation time then fingerprint, since a revoked name can come back, and an `after` naming no operator answers `400`, operators never being deleted.
- `after` only positions the other scans: a well-formed key from another organization or of a deleted item reveals nothing, since the scan stays inside the caller's own list, and refusing it would break a walk whose cursor item was deleted.
- How deliveries are queued and retried is in [the job queue](../architecture/overview.md#job-queue).

## Admin routes

Operators manage organizations, their limits and their service accounts through the admin routes, which the admin process serves on its own port over strict post-quantum mutual TLS. An operator's credential is a client certificate rather than a key, see [the admin API](../architecture/security.md#the-admin-api) and [ADR 0004](../adr/0004-admin-process-post-quantum-mtls.md).

- The client presents a certificate with an ML-DSA key, whose chain the server verifies against `ADMIN_CLIENT_CA`, over TLS 1.3 with an ML-KEM key exchange.
- A refused certificate, key exchange or version fails the TLS handshake, with no HTTP status.
- A connection with no peer certificate, or one that is not a registered, unrevoked operator, answers `401` with an empty body.
- Renewing a certificate is the one route an operator may call only for their own name: any other caller answers `403`, see [concepts](../product/concepts.md#organizations-and-service-accounts).
- A client certificate over its budget answers `429` with `Retry-After`, each certificate having its own budget per tier.
- Errors otherwise follow the [API conventions](https://kourou.neblens.com/use/reference/api-conventions/#reading-an-error).
