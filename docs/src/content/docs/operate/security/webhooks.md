---
title: Webhooks
description: Why a webhook cannot reach your internal network, and how each delivery is protected.
sidebar:
  order: 8
---

A webhook URL is chosen by a client, so it could point at an internal service.

- Kourou refuses, when connecting, any destination on a private, loopback, link-local, shared, reserved, multicast or unspecified address, or a NAT64 or 6to4 address embedding one, unless you allow its range in `API_WEBHOOK_ALLOWED_CIDRS` or `API_WEBHOOK_HTTP_CIDRS`.
- Checking when connecting, rather than when the URL is saved, also defeats DNS rebinding.
- A plain `http` delivery reaches only a range in `API_WEBHOOK_HTTP_CIDRS`, which is empty by default.
- A plain `http` delivery travels unencrypted, so the API refuses to start on a range outside the private and loopback ones.
- Every range in `API_WEBHOOK_HTTP_CIDRS` lets any client post to a plain `http` service in it, on any port, so list each receiver's address as a `/32` (or `/128`) rather than a whole internal network.
- Each delivery follows no redirect, and is signed with HMAC-SHA256.

## Next steps

- [Configuration](/operate/guides/custom-deployment/configuration/) describes `API_WEBHOOK_ALLOWED_CIDRS` and `API_WEBHOOK_HTTP_CIDRS`.
- [Rate limits](/operate/security/rate-limits/): how Kourou cuts a flood of requests.
