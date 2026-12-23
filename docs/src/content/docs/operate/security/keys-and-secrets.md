---
title: Keys and secrets
description: How Kourou stores service account keys, subscription secrets and storage location key pairs, and how its clients keep a key from leaving for another host.
sidebar:
  order: 7
---

- A service account key is shown once, and Kourou stores only its hash, so reading the database yields no usable key.
- A service account's key rotates in place: the old key works for a grace of 0 to 7 days, 1 hour by default, then is refused, and at most two keys work at once.
- Without a master key, a subscription's secret is stored as is, since signing needs it, so protect database access and [backups](/operate/guides/install/back-up-and-restore-a-compose-install/) like the link key.
- With a master key set, each new subscription secret is stored encrypted, and existing ones are encrypted by the next `migrate up` run with an admin token, see [encrypt builds and subscription secrets at rest](/operate/guides/custom-deployment/encrypt-builds-at-rest/).
- The key pairs of a [storage location](/operate/guides/storage-locations/declare-a-storage-location/) never appear in an answer or a list, not even their IDs, and the admin process's database user cannot read them.
- Without a master key, those key pairs sit in plaintext in the database and its backups, so turn encryption on before you declare a location.
- With a master key set, they are stored encrypted, existing ones by the next `migrate up` run with an admin token, and the admin process's token can encrypt and never decrypt. A backup taken before still holds them in plaintext, so [replace them](/operate/guides/storage-locations/declare-a-storage-location/#replace-a-key-pair).
- With a master key set, each new build file is encrypted before it reaches the storage, and only the key wrapped by your key service is stored, so a copied bucket yields no readable build, see [encrypt builds at rest](/operate/guides/custom-deployment/encrypt-builds-at-rest/).
- Builds stored before you set a master key stay in plaintext, and losing the master key makes every encrypted build unreadable, and every encrypted subscription secret and storage location key pair unusable.
- You rotate the master key in your key service, then rewrap what Kourou stores without rewriting any build file, see [rotate the master key](/operate/guides/custom-deployment/encrypt-builds-at-rest/#rotate-the-master-key), which [one command](/operate/reference/client/compose/rotate-the-master-key/) does on a Compose install with OpenBao in the project.
- The kourou CLI and the Go SDK refuse a plain `http` URL except to a loopback address, and never follow a redirect, so a key never leaves for another host.

## Next steps

- [Hand out service accounts](/operate/guides/organizations/hand-out-service-accounts/), and rotate a key.
- [Webhooks](/operate/security/webhooks/): how subscriptions deliver events safely.
