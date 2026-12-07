---
paths:
  - "**/*.go"
  - "**/*.rs"
---

# API security

The API is the trust boundary: every client uses a service account, and only the API reaches the storage.

## Authentication and authorization

- Authenticate every route but the health check and signed links.
- Answer `401` with no detail to a missing, wrong or withdrawn key, so a refused request learns nothing about what exists.
- Derive the organisation from the authenticated service account, never from the request.
- Scope every query, and every object key's prefix, by that organisation, or for a signed link by the IDs its signature covers.
- Answer `404` both for a missing resource and for another organisation's.
- Recheck a service account's access on every request, so a withdrawn access stops at once.

## Admin API

- Serve `/admin/` routes only from the admin process, to clients holding a trusted ML-DSA certificate over TLS 1.3 with an ML-KEM key exchange.
- The admin client (`client/admin`) holds itself to the same policy, refusing a server whose chain carries a non-ML-DSA key or that offers no ML-KEM key exchange.
- Return a new service account key once, at registration.

## Input validation

- Decode JSON with `DisallowUnknownFields` (`deny_unknown_fields` in Rust).
- Validate request shape and names in `api`, and domain values (checksums, IDs) in their domain package, before any database or storage call.
- Cap every request body with `http.MaxBytesReader` (axum's `DefaultBodyLimit` in Rust), and every uploaded file at its own size cap.
- Verify an upload's checksum before marking it stored, and refuse it on mismatch.
- Treat every uploaded model as hostile: only a runner opens it, never the API or the worker.

## SQL

- Never build queries by concatenating or interpolating input; use bound parameters.
- Use an allow-list for what cannot be bound (ORDER BY columns).

## Signed links

- Sign upload and download links with an HMAC over the resource IDs, the file and the expiry, and compare with `hmac.Equal`.
- Check expiry when an upload or download starts, so a long transfer finishes.

## Secrets and errors

- Never hardcode or commit secrets; read them from the environment.
- Store service account keys hashed, never in clear.
- Keep secrets, keys and connection strings out of logs and error responses.
- Return generic errors to clients, never a stack trace, Go error text, SQL or storage key, and log a server error's details server-side.
