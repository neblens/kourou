---
paths:
  - "**/*.go"
---

# API security

The API is the trust boundary: every client is a system, and only the API reaches the storage.

## Authentication and authorization

- Authenticate every route but the health check and signed download links.
- Answer `401` with no detail to a missing, wrong or withdrawn key, so a refused request learns nothing about what exists.
- Derive the organisation from the authenticated system, never from the request.
- Scope every query, and every object key's prefix, by that organisation.
- Answer `404` both for a missing resource and for another organisation's.
- Recheck a system's access on every request, so a withdrawn access stops at once.

## Admin API

- Accept only the `ADMIN_KEY` on `/admin/` routes, compared with `subtle.ConstantTimeCompare`, and never accept it on system routes.
- Return a new system key once, at registration.

## Input validation

- Decode JSON with `DisallowUnknownFields` and validate every field before it reaches domain code.
- Cap every request body with `http.MaxBytesReader`, uploads at their stated part size.
- Verify an upload's checksum before marking it stored, and refuse it on mismatch.
- Treat every uploaded model as hostile: only a runner opens it, never the API or the worker.

## SQL

- Never build queries by concatenating or interpolating input; use bound parameters.
- Use an allow-list for what cannot be bound (ORDER BY columns).

## Signed links

- Sign download links with an HMAC over the file and the expiry, and compare with `hmac.Equal`.
- Check expiry when a download starts, so a long download finishes.

## Secrets and errors

- Never hardcode or commit secrets; read them from the environment.
- Store system keys hashed, never in clear.
- Keep secrets, keys and connection strings out of logs and error responses.
- Return generic errors to clients and log details server-side, never a stack trace, SQL or storage key.
