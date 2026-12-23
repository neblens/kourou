---
title: Keys and secrets
description: How Kourou stores service account keys, subscription secrets and storage location key pairs, and how its clients keep a key from leaving for another host.
sidebar:
  order: 7
---

- A service account key is shown once, and Kourou stores only its hash, so reading the database yields no usable key.
- A service account's key rotates in place: the old key works for a grace of 0 to 7 days, 1 hour by default, then is refused, and at most two keys work at once.
- Every install has a master key, held by its key service, OpenBao or Vault Enterprise, see [encrypt builds and subscription secrets at rest](/operate/guides/custom-deployment/encrypt-builds-at-rest/).
- Each subscription secret is stored encrypted, since signing needs it back.
- The key pairs of a [storage location](/operate/guides/storage-locations/declare-a-storage-location/) never appear in an answer or a list, not even their IDs, and the admin process's database user cannot read them.
- Those key pairs are stored encrypted, and the admin process's token can encrypt and never decrypt.
- Subscription secrets stored by an install that had no key service are encrypted by the `migrate up` run that brings it one. A backup taken before still holds them in plaintext, so protect it like the link key, and have the teams calling Kourou create their subscriptions again.
- Each new build file is encrypted before it reaches the storage, and only the key wrapped by your key service is stored, so a copied bucket yields no readable build.
- Builds stored before the install had a master key stay in plaintext, and losing the master key makes every encrypted build unreadable, and every encrypted subscription secret and storage location key pair unusable.
- You rotate the master key in your key service, then rewrap what Kourou stores without rewriting any build file, see [rotate the master key](/operate/guides/custom-deployment/encrypt-builds-at-rest/#rotate-the-master-key), which [one command](/operate/reference/client/compose/rotate-the-master-key/) does on a Compose install with OpenBao in the project.
- The kourou CLI and the Go SDK refuse a plain `http` URL except to a loopback address, and never follow a redirect, so a key never leaves for another host.

## Next steps

- [Hand out service accounts](/operate/guides/organizations/hand-out-service-accounts/), and rotate a key.
- [Webhooks](/operate/security/webhooks/): how subscriptions deliver events safely.
