---
title: Rate limits
description: How Kourou limits requests per address, service account and operator, so a flood is cut before it reaches the database.
sidebar:
  order: 9
---

- The services API limits each client IP address before checking the key, then each service account per tier, so a flood is cut before it reaches the database.
- Sending chunks is one of those tiers: 240 chunks a minute per service account by default, counted once the upload link verifies, so a 64 MiB chunk size caps one account near 256 MiB/s and a forged link spends nothing.
- You can also set a budget per organization and tier, shared by all its service accounts: a request passes only if it fits both its account's budget and its organization's, see [Set an organization's rate limits](/operate/guides/limits/set-organization-rate-limits/).
- Each services or devices API replica counts every limit on its own, organization budgets included, so a limit applies per replica, not per install.
- The devices API limits each client IP address, and the admin process each operator certificate.
- Behind a proxy, each process reads the client address from the proxy only when you list it as trusted, so each client keeps its own budget.

## Next steps

- [Configuration](/operate/guides/custom-deployment/configuration/#rate-limits) gives the budgets and how to change them.
- [Run Kourou behind a proxy](/operate/guides/install/run-behind-a-proxy/) with its trusted addresses.
