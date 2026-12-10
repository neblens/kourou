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

The storage is never reachable from outside: the API receives and serves every byte itself, and Postgres and the storage stay on a private network, see [deployment.md](../operations/deployment.md#network).

Every organisation shares one bucket or directory, each under its own key prefix. The prefix is derived from the authenticated organisation, never from the request, so a client cannot address another organisation's files. In the API, another organisation's resource answers exactly like a missing one, so a caller cannot even learn that it exists.

## Keys and service accounts

A service account key is shown once, when the account is registered, and only its hash is stored, so reading the database yields no usable key. A refused key answers `401` with an empty body, so it reveals nothing.

## Least privilege between processes

The API and the admin process run separately, with separate database roles and schemas, see [database.md](database.md).

- The API faces the public network and holds the storage credentials and the link key, but cannot read or change organisations, caps or service accounts.
- The admin process controls every client credential, but holds no storage credentials and no link key, and cannot touch models.

## Signed links

Devices and site relays never hold a key. A client with a key mints a short-lived signed link, and hands it to the device. The link rules (one file, lifetimes, checked when the transfer starts, kept after a withdrawal) are in [signed links](../product/concepts.md#signed-links); this section covers how they are enforced.

- An upload link signs the file's canonical path and its expiry, with one key derived from `API_LINK_KEY`.
- A download link signs the file's path, the organisation and the expiry, with a second key derived from `API_LINK_KEY`.
- Two derived keys mean an upload link can never open a download, and the reverse.
- Rotating `API_LINK_KEY` voids every open link at once.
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

The API limits requests per client IP before authentication, then per service account and endpoint tier, so a flood is cut before it costs a database lookup. The admin process limits per client certificate, after the certificate check. See [configuration.md](../reference/configuration.md#rate-limits) for the budgets and proxy handling.

## Telemetry

Telemetry must never leak a credential: query strings can carry a signed link, and headers a key. What is never exported, and how client trace context is handled, is listed under [observability](overview.md#observability).

## Related

- The clients refuse a URL that could leak a credential and never follow a redirect, see [clients.md](../reference/clients.md).
- Only collaborators can open a pull request, since a change from an unknown author is a supply-chain risk, see [CONTRIBUTING.md](../../CONTRIBUTING.md).

## Open questions

- Whether withdrawing a service account must void the links it created at once, rather than letting them run until they expire: an hour for an upload and up to a day for a download.
- How a later version checks and exports hostile models safely, through runner isolation, see [ADR 0003](../adr/0003-runner-jobs-volume.md).
