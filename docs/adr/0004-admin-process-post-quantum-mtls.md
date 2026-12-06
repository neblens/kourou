# 0004. The admin API is its own process over post-quantum mutual TLS

## Status

Accepted.

## Context

- The admin API creates organisations and service accounts, so whoever reaches it controls every client credential.
- It shared the API's process, which holds the storage credentials and faces the public network, and a shared bearer key guarded it.
- A recorded handshake or a forged signature must not expose or replace an operator's credential years later.

## Decision

- The admin API runs as its own binary, `admin` (Rust crate `kourou-admin-server`, `server/admin`), on `ADMIN_PORT`, and the API answers `404` on `/admin/`.
- The admin process reads only the database settings and its TLS files, with no storage credentials and no link key.
- The API reads `LINK_KEY` instead of `ADMIN_KEY`, only to sign upload links.
- The admin process terminates TLS itself: TLS 1.3 only, with key exchange limited to X25519MLKEM768, SECP256R1MLKEM768 and MLKEM1024.
- It requires a client certificate verified against `ADMIN_CLIENT_CA`, and every certificate of the chain, like the server's, carries an ML-DSA key.
- It refuses to start with a certificate lacking an ML-DSA key, an empty bundle or a missing file.
- There is no classical fallback: a refused certificate, key exchange or version fails the handshake.
- Rejected: keeping the bearer key behind a TLS proxy, which leaves a forgeable classical credential and the storage credentials in the same process.

## Consequences

- A compromised admin process reaches only Postgres, and the admin port stays on a private network.
- rustls refuses a connection with no client certificate at the handshake, so no handler sees one.
- A hosted offering and the future `kouadm` CLI need an ML-DSA client certificate.
- There is no CRL: revoke a certificate by removing it from the bundle, or rotating the CA, and restarting.
- Certificates are read at startup only.
- There is no `/healthz` on the admin port, so probes use TCP.
- The server key is a PKCS#8 ML-DSA key, in OpenSSL's default format or seed-only.
- `kouadm certs` issues the certificates.
- A Rust client built on rustls (`kouadm`) presents its ML-DSA certificate to the admin process, proven against it.
