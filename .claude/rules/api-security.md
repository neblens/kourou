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

- Keep the admin TLS policy in `core/pqtls`, and the rest of the admin connection as [security.md](../../contributing/architecture/security.md#the-admin-api) describes.
- Return a new service account key once, at registration or rotation.

## Input validation

- Decode JSON with `DisallowUnknownFields`.
- Validate request shape and organization and service account names in `api` and `admin`, and domain values (model and version names, checksums, IDs) in their domain package, before any database or storage call.
- Cap every request body with `http.MaxBytesReader`, and every uploaded file at its own size cap.
- Verify an upload's checksum before marking it stored, and refuse it on mismatch.
- Never open an uploaded file, see [hostile files](../../contributing/architecture/security.md#hostile-files).

## SQL

- Never build queries by concatenating or interpolating input; use bound parameters.
- Use an allow-list for what cannot be bound (ORDER BY columns).

## Signed links

- Keep the enforcement [security.md](../../contributing/architecture/security.md#signed-links) describes and the rules `docs/src/content/docs/operate/security/signed-links.md` publishes, the private key in the API only and the public key in the devices process.

## Secrets and errors

- Never hardcode or commit secrets; read them from the environment.
- Store service account keys hashed, never in clear.
- Keep secrets, keys and connection strings out of logs and error responses.
- Return generic errors to clients, never a stack trace, Go error text, SQL or storage key, and log a server error's details server-side.
