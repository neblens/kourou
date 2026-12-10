# Security model

This page gathers the security boundaries that shape Kourou's design, and why each exists. Read it before touching authentication, signed links, file handling, webhooks or the admin API. To report a vulnerability, see [SECURITY.md](../../SECURITY.md).

## What Kourou protects

Kourou holds a company's trained models, which are often its most valuable intellectual property, and hands them to devices in the field. The design assumes that:

- uploaded files may be hostile,
- the public network is hostile, and devices can be stolen,
- either server process could one day be compromised, so each should expose as little as possible.

## Hostile files

An uploaded file is treated as hostile, because a model file can carry code that runs when a framework loads it. So nothing in Kourou opens one. The API streams the bytes to the storage, checks their SHA-256 against the one the client declared, and serves them back as `application/octet-stream`. It never parses the format, and never checks that the content matches the model's declared runtime.

This is why export and model checks are not built yet: they need to open files, which will only happen in isolated runners with no network, no secret and no storage access, see [ADR 0003](../adr/0003-runner-jobs-volume.md).

## Private storage and tenant isolation

The storage is never reachable from outside: the API and the devices API receive and serve every byte themselves, and Postgres and the storage stay on a private network, see [deployment.md](../operations/deployment.md#network).

Every organisation shares one bucket or directory, each under its own key prefix. The prefix is derived from the authenticated organisation, never from the request, so a client cannot address another organisation's files. In the API, another organisation's resource answers exactly like a missing one, so a caller cannot even learn that it exists.

## Keys and service accounts

A service account key is shown once, when the account is registered, and only its hash is stored, so reading the database yields no usable key. A refused key answers `401` with an empty body, so it reveals nothing.

## Least privilege between processes

The API, the devices API and the admin process run separately, with separate database roles, see [database.md](database.md) and [ADR 0006](../adr/0006-device-api-and-asymmetric-links.md).

- The API faces clients and holds the storage credentials with write access and the link private key, but cannot read or change organisations, caps or service accounts.
- The devices API faces the public network and the least trusted callers, so it holds the least: read-only storage credentials and the link public key. It can verify a link but never mint one, writes no file, and reads no table but the migration history, only a few database functions.
- The admin process controls every client credential, but holds no storage credentials and no link key, and cannot touch models.

## Signed links

Devices and site relays never hold a key. A client with a key mints a short-lived signed link, and hands it to the device. The link rules (one file, bound to its account, lifetimes, checked when the transfer starts, refused once the account is withdrawn) are in [signed links](../product/concepts.md#signed-links); this section covers how they are enforced.

- A link is signed with ML-DSA-44, so a forged signature cannot be produced later with a quantum computer, as with the admin certificates.
- Only the API holds the private key, and the devices API holds the public key, so compromising the devices API never lets an attacker mint a link.
- The signature covers the purpose (upload or download), the organisation, the service account, the file's IDs and the expiry, so a link cannot be altered, and an upload link can never open a download, nor the reverse.
- An ID must be a canonical UUID before the signature is checked, so two spellings of one ID never sign differently.
- The service account is part of the signature, and each request checks that it is still active, so a link dies with its account: a download already running finishes, and its `Range` resume is refused.
- Any invalid link answers the same `403`, whatever is wrong with it.
- Rotating the key pair voids every open link at once.
- A download refused for the monthly limit answers with the limit and the month's total, which the link holder can read, so a link reveals that organisation's usage figures.

## The admin API

Whoever reaches the admin API controls every client credential, so it runs in its own process, on a port that should stay on a private network, behind strict post-quantum mutual TLS, see [ADR 0004](../adr/0004-admin-process-post-quantum-mtls.md). The goal is that a recorded handshake or a forged signature cannot expose or replace an operator's credential years later.

- TLS 1.3 only, with ML-KEM key exchange only; the exact policy lives in `core/pqtls`, shared by the server and its clients.
- The client presents a certificate verified against `ADMIN_CLIENT_CA`, and every certificate of the chain, like the server's, carries an ML-DSA key.
- There is no classical fallback: a refused certificate, key exchange or version fails the handshake, with no HTTP status.
- Clients must be Go 1.27 or later for now, since curl and other OpenSSL clients never present an ML-DSA certificate.

Issuing, revoking and loading certificates is covered in [deployment.md](../operations/deployment.md#admin-certificates).

## Webhooks

A webhook URL is chosen by a client, so it could point at an internal service or a cloud metadata endpoint (server-side request forgery). The API therefore refuses, at connect time, any destination on a non-public address: private, loopback, link-local, shared, reserved, multicast, unspecified, or a NAT64 or 6to4 address embedding one. Checking at connect time, rather than when the URL is saved, also stops DNS rebinding. An operator opens specific ranges with `API_WEBHOOK_ALLOWED_CIDRS`, see [configuration.md](../reference/configuration.md).

Each delivery is further constrained (`https` only, no proxy or redirect, a short timeout, bounded reads) and signed with HMAC-SHA256 and the subscription's secret, so a receiver can check it came from Kourou, see [the delivery rules](../reference/http-api.md#deliveries).

A subscription's secret is stored as is, since signing needs it, so database access and backups deserve the same protection as the link key.

## Rate limits

The API limits requests per client IP before authentication, then per service account and endpoint tier, so a flood is cut before it costs a database lookup. The devices API limits per client IP only. The admin process limits per client certificate, after the certificate check. See [configuration.md](../reference/configuration.md#rate-limits) for the budgets and proxy handling.

## Telemetry

Telemetry must never leak a credential: query strings can carry a signed link, and headers a key. What is never exported, and how client trace context is handled, is listed under [observability](overview.md#observability).

## Related

- The clients refuse a URL that could leak a credential and never follow a redirect, see [clients.md](../reference/clients.md).
- Only collaborators can open a pull request, since a change from an unknown author is a supply-chain risk, see [CONTRIBUTING.md](../../CONTRIBUTING.md).

## Open questions

- How a later version checks and exports hostile models safely, through runner isolation, see [ADR 0003](../adr/0003-runner-jobs-volume.md).
