# 0006. Devices are served by their own process, through ML-DSA signed links

## Status

Accepted.

## Context

- Devices are the most exposed callers: they hold no key, can be stolen, and are many.
- Downloads were served by the API, the process that holds the storage credentials, the link key and the right to write every model, so a flaw reached by a device reached all of them.
- A device only reads one file, so its process needs far less than the API does.
- The links that let a device in must be unforgeable by that process, or compromising it would let an attacker mint links.

## Decision

- Device downloads run as their own binary, `server/devices/cmd/devices`, on `DEVICES_PORT`, serving signed links only.
- The API stays the only process that mints links, and its download links point at the devices surface through `API_DEVICES_URL`.
- Links are signed with ML-DSA-44: the API holds the private key (`API_LINK_SIGNING_KEY`) and the devices process holds only the public key (`DEVICES_LINK_PUBLIC_KEY`), so it can verify a link but never mint one.
- The signature covers the purpose, the organization, the service account, the file's IDs and the expiry, so a link is bound to the account that minted it and is refused once that account is withdrawn.
- The devices process connects with its own database role, `kourou_devices`, which reads no table but the migration history and runs only `SECURITY DEFINER` functions, see [database.md](../architecture/database.md#functions-across-the-schemas).
- It holds read-only storage credentials, and the services API no longer serves downloads at all.
- Rejected: one process with two ports, which keeps the storage write credentials, the signing key and the public-facing code of every device request in the process that holds every model.
- Rejected: HMAC links with a key shared by both processes, since a compromised devices process could then mint upload links and download links for any file.

## Consequences

- A compromised devices process can read the files whose links it holds, and nothing else: it cannot write storage, mint a link or read a table.
- Operators run a third process, generate a key pair with `kouadm certs link-keys`, and expose only the devices port to the public network, see [requirements](https://kourou.neblens.com/operate/guides/custom-deployment/requirements/#network).
- Rotating the pair voids every open link.
- Withdrawing a service account voids the links it minted, since each request checks the account.
- The services API and the devices process each own a surface under `/v1`, behind a proxy that maps one prefix to each.
- Revisit if a signature scheme or key size changes: a link grows with its signature, about 3.5 KB for a download link.
