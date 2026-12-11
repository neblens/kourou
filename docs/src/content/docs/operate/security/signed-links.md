---
title: Signed links
description: Why devices download with a short-lived signed link instead of a key, and why the links resist quantum attacks.
sidebar:
  order: 4
---

A key on a device would expose every model the day one device is stolen, so devices download only with a signed link.

- A client with a key mints a link for one build, valid from 1 minute to 1 day, and hands it to the device.
- A link opens only the file it names, for download only, and an upload link never downloads.
- A link is bound to the service account that minted it, and stops working once that account is withdrawn, but a key rotation leaves it working.
- Every invalid link answers the same `403`, whatever is wrong with it.
- A download refused for the monthly limit states the limit and the month's total, so a link holder can read those two figures.

## The link key pair

- Links are signed with ML-DSA-44, a post-quantum signature, so a future quantum computer cannot forge one.
- Only the services API holds the private key, and the devices API holds only the public key, so a compromised devices API can check links but never mint one.
- Rotating the link key pair voids every open link at once.

## Next steps

- [Create the keys and certificates](/operate/guides/custom-deployment/create-keys-and-certificates/#create-the-link-key-pair), the link key pair included.
- [Process separation](/operate/security/process-separation/): what each process holds.
