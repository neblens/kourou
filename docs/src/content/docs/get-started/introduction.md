---
title: Introduction
description: What Kourou does today, what it does not do, and who calls it.
sidebar:
  order: 1
---

Kourou stores trained models and serves the builds that embedded devices run, such as cameras, robots and industrial sensors.
You run it in your own cloud, next to your own data, so your models never leave your infrastructure.

## What Kourou does

- It stores each model once, with its versions and one build per runtime and quantization.
- It checks the SHA-256 of every build file and refuses a damaged one.
- It accepts build files up to 2 GiB by default, a cap your operator can raise, sent in chunks so an interrupted upload resumes where it stopped.
- It hands devices signed links that open one file for 1 minute to 1 day, 1 hour by default, so no device holds a permanent key.
- It notifies your systems by webhook each time a build is stored.
- It keeps organisations apart, each with its own storage and monthly download limits.

## What Kourou does not do

- It does not convert a trained model into a build yet: today your team uploads each build file.
- It never opens an uploaded file, so it accepts any format and checks only its size and checksum.
- It does not train models.

## Who calls Kourou

Kourou's clients are software, not people.
A training pipeline, a fleet management platform or a site relay calls the API with a service account that an operator registers for it.
Engineers reach the API through the `kourou` CLI, the Go SDK or plain HTTP.

A trusted client mints a download link and hands it to the device.

Operators run the install: they create organisations, set their limits and register service accounts with the `kouadm` CLI.

## Project status

Kourou is early and has no release yet.
The source code and its issues live on [GitHub](https://github.com/neblens/kourou).
