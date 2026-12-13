---
title: Webhooks
description: Why a webhook cannot reach your internal network, and how each delivery is protected.
sidebar:
  order: 8
---

A webhook URL is chosen by a client, so it could point at an internal service.

- Kourou refuses, when connecting, any destination on a private, loopback, link-local, shared, reserved, multicast or unspecified address, or a NAT64 or 6to4 address embedding one, unless you allow its range in `API_WEBHOOK_ALLOWED_CIDRS`.
- Checking when connecting, rather than when the URL is saved, also defeats DNS rebinding.
- Each delivery is `https` only, follows no redirect, and is signed with HMAC-SHA256.

## Next steps

- [Configuration](/operate/guides/custom-deployment/configuration/) describes `API_WEBHOOK_ALLOWED_CIDRS`.
- [Rate limits](/operate/security/rate-limits/): how Kourou cuts a flood of requests.
