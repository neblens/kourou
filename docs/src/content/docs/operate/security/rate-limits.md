---
title: Rate limits
description: How Kourou limits requests per address, service account and operator, so a flood is cut before it reaches the database.
sidebar:
  order: 9
---

- The services API limits each client IP address before checking the key, then each service account per tier, so a flood is cut before it reaches the database.
- The devices API limits each client IP address, and the admin process each operator certificate.
- Behind a proxy, each process reads the client address from the proxy only when you list it as trusted, so each client keeps its own budget.

## Next steps

- [Configuration](/operate/guides/custom-deployment/configuration/#rate-limits) gives the budgets and how to change them.
- [Run Kourou behind a proxy](/operate/guides/install/run-behind-a-proxy/) with its trusted addresses.
