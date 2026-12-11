---
title: Admin access
description: Why the admin API accepts only operators holding a certificate from your own CA, over post-quantum TLS.
sidebar:
  order: 5
---

The admin process manages organizations, their limits and their service accounts, so only an operator holding a client certificate issued by your own CA reaches it.

- The admin API accepts only TLS 1.3 with an ML-KEM key exchange, and ML-DSA certificates on both sides, with no classical fallback, so a handshake recorded today cannot be broken later by a quantum computer.
- The admin process terminates its own TLS, so it stays off any proxy, and `curl` cannot reach it: operators use `kouadm`.
- Each operator holds their own certificate, but there is no revocation list yet: cutting one off means trusting a new CA and restarting the admin process.

## Next steps

- [Manage operator access](/operate/guides/operations/manage-operator-access/) to add or remove an operator.
- [Process separation](/operate/security/process-separation/): what the admin process holds.
