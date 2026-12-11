---
paths:
  - "**/*.go"
---

# API security

The API is the trust boundary: every client uses a service account, and only the API reaches the storage.

## Authentication and authorization

- Authenticate every services API route but the health check and signed upload links, and never read a key on the devices API.
- Answer `401` with no detail to a missing, wrong or withdrawn key, so a refused request learns nothing about what exists.
- Derive the organization from the authenticated service account, never from the request.
- Scope every query, and every object key's prefix, by that organization, or for a signed link by the IDs its signature covers.
- Answer `404` both for a missing resource and for another organization's.
- Recheck a service account's access on every request, so a withdrawn access stops at once.

## Admin API

- Serve `/admin/` routes only from the admin process, to clients holding a trusted ML-DSA certificate over TLS 1.3 with an ML-KEM key exchange.
- Return a new service account key once, at registration or rotation.

## Input validation

- Decode JSON with `DisallowUnknownFields`.
- Validate request shape and organization and service account names in `api` and `admin`, and domain values (model and version names, checksums, IDs) in their domain package, before any database or storage call.
- Cap every request body with `http.MaxBytesReader`, and every uploaded file at its own size cap.
- Verify an upload's checksum before marking it stored, and refuse it on mismatch.
- Treat every uploaded file as hostile: nothing in Kourou opens it.

## SQL

- Never build queries by concatenating or interpolating input; use bound parameters.
- Use an allow-list for what cannot be bound (ORDER BY columns).

## Signed links

- Sign upload and download links with ML-DSA-44 over the purpose, the organization, the service account, the resource IDs and the expiry, so one kind never opens the other.
- Keep the private key in the API only: the devices process holds the public key and verifies, never signs.
- Require canonical UUIDs before verifying, and answer every invalid link with the same `403`.
- Refuse a link once its service account is withdrawn, checked on every request.
- Check expiry when an upload or download starts, so a long transfer finishes.

## Secrets and errors

- Never hardcode or commit secrets; read them from the environment.
- Store service account keys hashed, never in clear.
- Keep secrets, keys and connection strings out of logs and error responses.
- Return generic errors to clients, never a stack trace, Go error text, SQL or storage key, and log a server error's details server-side.
