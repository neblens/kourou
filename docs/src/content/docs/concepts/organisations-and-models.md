---
title: Organisations and models
description: The concepts a Kourou client works with, from organisations to builds.
---

Everything in Kourou belongs to an organisation, and a client works on models, their versions and their builds.

## Organisations

An organisation is a company or a team using Kourou, and the unit of isolation.

- An install starts with one `default` organisation, so a single company needs no setup.
- An operator creates more organisations and sets their storage and monthly download limits.
- An organisation never sees another one's data, not even to learn that something exists.
- Organisations are never deleted.

## Service accounts

A service account is the identity a client calls with, holding its own key.

- An operator registers it, and its key is shown once.
- It sees and changes only its organisation's resources.
- An operator can withdraw it at any time: its key and the links it minted stop working, and what it created stays with the organisation.

## Models

A model is the long-lived identity of a trained model, such as "Defect detector".

- When you register a model, you declare the builds it accepts: each runtime and the quantizations allowed for it.
- The runtimes are `onnxruntime`, `litert` and `executorch`.
- The quantizations are `fp32`, `fp16`, `int8` and `int4`.
- The declaration never changes, so a pipeline cannot upload a build nobody planned for.
- Tags such as `project=acme` group models, and a tag can carry its own storage limit.

## Versions

A version is one trained iteration of a model, such as `1.4.0`.

- It holds no file itself, only the builds made from that iteration.
- It holds at most one build per runtime and quantization.

## Builds

A build is what a device runs: one file for one version, in one runtime and quantization.

- A build is accepted only for a runtime and quantization its model declares.
- Kourou checks the SHA-256 you declare and the size limit before storing it.
- An upload stays resumable for 1 hour to 30 days, 24 hours by default.
- A device downloads a build only through a signed link, which lasts from one minute to a day, an hour by default.
