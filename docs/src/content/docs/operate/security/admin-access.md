---
title: Admin access
description: Why the admin API accepts only operators holding a certificate from your own CA, over post-quantum TLS.
sidebar:
  order: 5
---

The admin process manages organizations, their limits and their service accounts, so only an operator holding a client certificate issued by your own CA reaches it.

- The admin API accepts only TLS 1.3 with an ML-KEM key exchange, and an ML-DSA key in every certificate of both chains, the CA's included, with no classical fallback, so a handshake recorded today cannot be broken later by a quantum computer.
- The admin process terminates its own TLS, so it stays off any proxy, and `curl` cannot reach it: operators use `kouadm`.
- Each operator holds their own certificate, and the admin process serves only certificates registered under an operator name and not revoked, so revoking one takes effect on its next request, with no restart and no new CA.
- Operator and admin server certificates expire well before the CA, see the [certificate lifetimes](/operate/reference/client/conventions/#profiles), so a stolen certificate stops working, and an operator renews before expiry, the old certificate being refused once its renewal is registered.
- An operator's private key can stay on their machine: they send a certificate request, and the CA holder signs it without ever seeing the key.

## Next steps

- [Manage operator access](/operate/guides/operations/operators/manage-operator-access/) to add, list or revoke an operator.
- [Process separation](/operate/security/process-separation/): what the admin process holds.
