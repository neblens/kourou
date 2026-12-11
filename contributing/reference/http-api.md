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
- Two `PUT`s of the same chunk at once with different bytes end like a checksum mismatch: the file restarts from byte 0 on the same link.
- A canceled upload stores nothing, even when its last chunk was completing.
- The monthly download limit check adds the bytes the devices process has served but not yet saved, so one process never overshoots between saves.
- How deliveries are queued and retried is in [the job queue](../architecture/overview.md#job-queue).

## Admin routes

Operators manage organizations, their limits and their service accounts through the admin routes, which the admin process serves on its own port over strict post-quantum mutual TLS. An operator's credential is a client certificate rather than a key, see [the admin API](../architecture/security.md#the-admin-api) and [ADR 0004](../adr/0004-admin-process-post-quantum-mtls.md).

- The client presents a certificate with an ML-DSA key, whose chain the server verifies against `ADMIN_CLIENT_CA`, over TLS 1.3 with an ML-KEM key exchange.
- A refused certificate, key exchange or version fails the TLS handshake, with no HTTP status.
- A connection with no peer certificate, or one that is not a registered, unrevoked operator, answers `401` with an empty body.
- A client certificate over its budget answers `429` with `Retry-After`, each certificate having its own budget per tier.
- Errors otherwise follow the [API conventions](https://kourou.neblens.com/use/reference/api-conventions/#reading-an-error).
