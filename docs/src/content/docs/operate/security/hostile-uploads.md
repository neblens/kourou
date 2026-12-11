---
title: Hostile uploads
description: Why nothing in Kourou ever opens an uploaded model file.
sidebar:
  order: 2
---

A model file can carry code that runs when a framework loads it, so nothing in Kourou ever opens one.

- Kourou streams the bytes to your storage, checks their SHA-256 against the one the client declared, and serves them back as `application/octet-stream`.
- It never parses the format, and never checks that the content matches the model's runtime.
- This is why Kourou does not convert models into builds yet: that needs to open files, which only an isolated environment with no network, no secret and no storage access may do.

## Next steps

- [Organization isolation](/operate/security/organization-isolation/): where those bytes are kept.
- [Security model](/operate/security/): every boundary Kourou keeps.
