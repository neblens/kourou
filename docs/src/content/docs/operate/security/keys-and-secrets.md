---
title: Keys and secrets
description: How Kourou stores service account keys and subscription secrets, and how its clients keep a key from leaving for another host.
sidebar:
  order: 7
---

- A service account key is shown once, and Kourou stores only its hash, so reading the database yields no usable key.
- A subscription's secret is stored as is, since signing needs it, so protect database access and backups like the link key.
- The kourou CLI and the Go SDK refuse a plain `http` URL except to a loopback address, and never follow a redirect, so a key never leaves for another host.

## Next steps

- [Hand out service accounts](/operate/guides/organizations/hand-out-service-accounts/), and replace a lost or leaked key.
- [Webhooks](/operate/security/webhooks/): how subscriptions deliver events safely.
