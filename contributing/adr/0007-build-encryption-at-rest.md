# 0007. Builds are encrypted at rest with per-build keys wrapped by the operator's master key

## Status

Accepted.

## Context

- A build is a customer's trained model, and the bucket may be shared, replicated or read by people who run the storage rather than Kourou.
- The operator must be able to cut off access to every build at once, and the key that does it must stay in the operator's hands, never in Kourou's database.
- Devices resume downloads with `Range`, so a file cannot be one encrypted blob that must be read from its start.
- Uploads retry chunks, so a retry must never encrypt different bytes under a nonce already used.

## Decision

- Each build gets its own AES-256 data key, and the file is encrypted in 64 KiB segments with AES-GCM, in `core/encryption`.
- Each segment has a random nonce, so a retried chunk never reuses a nonce with a different plaintext.
- The additional authenticated data is the segment's index and a final flag, so segments cannot be reordered, dropped or truncated unnoticed.
- The data key is wrapped by the operator's master key in the Transit engine of an OpenBao or Vault Enterprise, and only the wrapped key is stored, in `api.builds.data_key`, see [database.md](../architecture/database.md#encrypted-values-and-storage-locations).
- The Transit client is a small HTTP driver in `server/common/driver/keys/transit`, with no Vault SDK.
- The key service sits behind the `model.Keys` interface, picked by `*_MASTER_KEY_DRIVER` as the storage is by `*_STORAGE_DRIVER`, so a cloud KMS driver can be added without touching the services.
- A new build asks the key service for a wrapped data key only, so a plaintext key exists only while a chunk is encrypted or a download decrypted.
- Every install has a master key from v0.2 on, and a build stored in plaintext before that is served as it is.
- A download asks the key service to unwrap the data key every time, so revoking the master key stops downloads at once.
- Rejected: a single GCM stream, which cannot serve a range without decrypting from the start.
- Rejected: AES-CTR, which keeps sizes and ranges trivial but leaves a tampered bucket object undetected until the device checks the whole file's SHA-256.
- Rejected: counter-derived nonces, since a retry could reuse one.
- Rejected: holding back each chunk's unaligned tail between requests, which would keep any chunk size but store partial plaintext state on the upload row.
- Rejected: a key held by Kourou, since the operator could then not revoke it.
- Rejected: the Vault SDK, since a small HTTP client covers what Kourou needs.

## Consequences

- Every chunk but the last must be a multiple of 64 KiB, and a chunk is at most 4 GiB, so the largest file an operator may allow is 9,999 x 4 GiB.
- The rule applies to every upload, so a client's chunks never depend on the install.
- A bucket object is 28 bytes larger per 64 KiB, while sizes, limits, tallies and the SHA-256 stay those of the plaintext file.
- A download decrypts from the segment holding the requested byte, so ranges and resumes work as before.
- Losing the master key makes every encrypted build unreadable, so the operator backs it up with the rest of the install.
- The key service is a new dependency of the services API and the devices API at startup and on every download: when it is down, an encrypted build cannot be served.
- A Compose install ships an OpenBao, any other install brings its own OpenBao or Vault Enterprise, and there is no key per organization.
- Master key rotation rewraps the stored keys and never the builds, see [encryption at rest](../architecture/security.md#encryption-at-rest).
