---
title: Security
description: The boundaries Kourou keeps around your models, your devices and your install, and why.
---

This page is for operators and security teams deciding whether Kourou can hold their models.
It explains each boundary Kourou keeps and the threat it answers.

Kourou holds trained models, often a company's most valuable intellectual property, and hands them to devices in the field.
Its design assumes that uploaded files may be hostile, that the public network is hostile and devices get stolen, and that any one process could one day be compromised.

## Uploaded files are never opened

A model file can carry code that runs when a framework loads it, so nothing in Kourou ever opens one.

- Kourou streams the bytes to your storage, checks their SHA-256 against the one the client declared, and serves them back as `application/octet-stream`.
- It never parses the format, and never checks that the content matches the model's runtime.
- This is why Kourou does not convert models into builds yet: that needs to open files, which only an isolated environment with no network, no secret and no storage access may do.

## Your storage stays private

Every byte passes through the services API or the devices API, so your bucket or directory is never reachable from outside.

- Postgres and the storage stay on a private network, see the [requirements](/operate/requirements/#network).
- Organisations share one bucket or directory, each under its own prefix, derived from the authenticated organisation and never from the request.

## Organisations never see each other

An organisation is the unit of isolation, and a client cannot even learn that another organisation's resource exists.

- A service account sees and changes only its own organisation's resources.
- Another organisation's resource answers the same `404` as a missing one.
- A missing, wrong or withdrawn key answers `401` with an empty body.

## Devices never hold a key

A key on a device would expose every model the day one device is stolen, so devices download only with a signed link.

- A client with a key mints a link for one build, valid from 1 minute to 1 day, and hands it to the device.
- A link opens only the file it names, for download only, and an upload link never downloads.
- A link is bound to the service account that minted it, and stops working once that account is withdrawn.
- Every invalid link answers the same `403`, whatever is wrong with it.
- Rotating the link key pair voids every open link at once.
- A download refused for the monthly limit states the limit and the month's total, so a link holder can read those two figures.

## Links and admin credentials resist quantum attacks

Kourou uses post-quantum cryptography wherever a forged signature or a recorded handshake could be exploited years later.

- Links are signed with ML-DSA-44, so a future quantum computer cannot forge one.
- Only the services API holds the private key, and the devices API holds only the public key, so a compromised devices API can check links but never mint one.
- The admin API accepts only TLS 1.3 with an ML-KEM key exchange, and ML-DSA certificates on both sides, with no classical fallback.

## Each process holds only what it needs

The three processes run separately, each with its own database user, so compromising one exposes as little as possible.

| Process       | Faces                          | Holds                                             | Never holds                                                             |
| ------------- | ------------------------------ | ------------------------------------------------- | ----------------------------------------------------------------------- |
| Services API  | Your software, with a key      | Write access to the storage, the link private key | Organisations, limits or service accounts                               |
| Devices API   | Devices, on the public network | Read-only storage access, the link public key     | Any table but the migration history, the link private key, write access |
| Admin process | Operators, with a certificate  | Organisations, limits and service accounts        | Storage credentials, link keys, models                                  |

## Keys and secrets

- A service account key is shown once, and Kourou stores only its hash, so reading the database yields no usable key.
- A subscription's secret is stored as is, since signing needs it, so protect database access and backups like the link key.
- The kourou CLI and the Go SDK refuse a plain `http` URL except to a loopback address, and never follow a redirect, so a key never leaves for another host.

## Webhooks cannot reach your internal network

A webhook URL is chosen by a client, so it could point at an internal service.

- Kourou refuses, when connecting, any destination on a private, loopback, link-local or other non-public address, unless your operator allows its range.
- Checking when connecting, rather than when the URL is saved, also defeats DNS rebinding.
- Each delivery is `https` only, follows no redirect, and is signed with HMAC-SHA256.

## Rate limits

- The services API limits each client IP address before checking the key, then each service account per tier, so a flood is cut before it reaches the database.
- The devices API limits each client IP address, and the admin process each operator certificate.
- The budgets are in [configuration](/operate/reference/configuration/#rate-limits).

## Reporting a vulnerability

Report a vulnerability privately, through [GitHub private vulnerability reporting](https://github.com/neblens/kourou/security/advisories/new), never in a public issue.
