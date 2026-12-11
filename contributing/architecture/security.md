# Security model

This page is for contributors touching authentication, signed links, file handling, webhooks or the admin API. The boundaries Kourou keeps, and the threat each answers, are published on the docs site in [security](https://kourou.neblens.com/operate/security/): hostile files, private storage, isolated organizations, keyless devices, post-quantum links and admin credentials, least privilege between processes, and webhooks kept off internal networks. This page keeps how the code enforces them, which a change must preserve. To report a vulnerability, see [SECURITY.md](../../SECURITY.md).

## Hostile files

Nothing in Kourou opens an uploaded file, since a model file can carry code that runs when a framework loads it. This is why export and model checks are not built yet: they need to open files, which will only happen in isolated runners with no network, no secret and no storage access, see [ADR 0003](../adr/0003-runner-jobs-volume.md).

## Organizations and processes

- The storage prefix is derived from the authenticated organization, never from the request, and another organization's resource answers exactly like a missing one.
- Each process has its own database role, see [database.md](database.md) and [ADR 0006](../adr/0006-device-api-and-asymmetric-links.md), and the devices API reads no table but the migration history, only a few database functions.

## Signed links

The link rules (one file, bound to its account, lifetimes, checked when the transfer starts) are in [signed links](../product/concepts.md#signed-links); this section covers how they are enforced.

- The signature covers the purpose (upload or download), the organization, the service account, the file's IDs and the expiry, so a link cannot be altered, and an upload link can never open a download, nor the reverse.
- An ID must be a canonical UUID before the signature is checked, so two spellings of one ID never sign differently.
- Each request checks that the link's service account is still active, so a download already running finishes, and its `Range` resume is refused.
- Any invalid link answers the same `403`, whatever is wrong with it.

## The admin API

Whoever reaches the admin API controls every client credential, so it runs in its own process behind strict post-quantum mutual TLS, see [ADR 0004](../adr/0004-admin-process-post-quantum-mtls.md).

- The exact TLS policy lives in `core/pqtls`, shared by the server and its clients.
- Every certificate of the client's chain, like the server's, carries an ML-DSA key, and there is no classical fallback.
- Clients must be Go 1.27 or later for now, since curl and other OpenSSL clients never present an ML-DSA certificate.
- A certificate signed by the CA is not enough: it must also be registered under an operator name and not revoked, otherwise the request answers `401`. The CA says who may be an operator, and the database says who is one now.
- Revocation takes effect on the certificate's next request, with no restart and no new CA, because every request looks the certificate up by its fingerprint.
- An operator cannot revoke their own certificate, so the install never loses its last working one by a slip.
- Registering an operator needs a certificate the CA signed and either a working operator, through the admin API, or database access, so neither a leaked CA key nor a stolen operator certificate alone enrolls a new operator.
- The first operator, and every operator once all are lost, is registered with database access, by `kouadm operators link`.
- A revoked certificate can never be registered again, while its name can be reused by a new certificate.

## Webhooks

A webhook URL is chosen by a client, so it could point at an internal service or a cloud metadata endpoint (server-side request forgery). The API refuses, when it connects, any destination on a private, loopback, link-local, shared, reserved, multicast or unspecified address, or a NAT64 or 6to4 address embedding one, unless `API_WEBHOOK_ALLOWED_CIDRS` opens it. A subscription's secret is stored as is, since signing needs it.

## Rate limits

The API limits requests per client IP before authentication, then per service account and endpoint tier, so a flood is cut before it costs a database lookup. The devices API limits per client IP only, and the admin process per client certificate, before the operator lookup, so an unregistered certificate cannot flood the database.

## Telemetry

Telemetry must never leak a credential: query strings can carry a signed link, and headers a key. What is never exported, and how client trace context is handled, is listed under [observability](overview.md#observability).

## Related

- Only collaborators can open a pull request, since a change from an unknown author is a supply-chain risk, see [CONTRIBUTING.md](../../CONTRIBUTING.md).

## Open questions

- How a later version checks and exports hostile models safely, through runner isolation, see [ADR 0003](../adr/0003-runner-jobs-volume.md).
