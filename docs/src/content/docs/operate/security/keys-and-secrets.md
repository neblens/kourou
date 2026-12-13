---
title: Keys and secrets
description: How Kourou stores service account keys and subscription secrets, and how its clients keep a key from leaving for another host.
sidebar:
  order: 7
---

- A service account key is shown once, and Kourou stores only its hash, so reading the database yields no usable key.
- A service account's key rotates in place: the old key works for a grace of 0 to 7 days, 1 hour by default, then is refused, and at most two keys work at once.
- A subscription's secret is stored as is, since signing needs it, so protect database access and [backups](/operate/guides/install/back-up-and-restore-a-compose-install/) like the link key.
- The kourou CLI and the Go SDK refuse a plain `http` URL except to a loopback address, and never follow a redirect, so a key never leaves for another host.

## Next steps

- [Hand out service accounts](/operate/guides/organizations/hand-out-service-accounts/), and rotate a key.
- [Webhooks](/operate/security/webhooks/): how subscriptions deliver events safely.
