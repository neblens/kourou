---
title: Organizations and service accounts
description: What an organization and a service account are, and how they keep the companies, teams and programs sharing an install apart.
sidebar:
  order: 2
---

## How an install is shared

An install holds one or more organizations, and each organization holds the models of one company or team.
Inside an organization, each program calling Kourou gets its own service account, and calls with that account's key.

For example, `acme-robotics` and `beta-drones` share your install.
The `training-pipeline` and `fleet-platform` service accounts of `acme-robotics` both see Acme's models, while the `ci-builds` service account of `beta-drones` sees only Beta's.

## Organizations

- An organization never sees another one's models, not even to learn that they exist.
- An install starts with a `default` organization, so an install serving one company needs no other.
- Add an organization for each company or team that must not see the others' models.
- Teams that may see each other's models can share one organization, and split its storage with tags, see [storage and download limits](/operate/guides/limits/storage-and-download-limits/).
- Organizations are never deleted, and two can share a name, so commands name an organization by its ID.

## Service accounts

- A service account is the identity of one program, such as a training pipeline or a fleet platform, never of a person.
- It belongs to one organization, and sees and changes only that organization's models.
- Its key is shown once, then Kourou keeps only a hash of it, so a lost key means rotating it for a new one.
- Give each program its own service account, so withdrawing one cuts off that program alone.
- Withdrawing it refuses its key and every link it minted at once, and the models it created stay with the organization.

## Next steps

- [Hand out service accounts](/operate/guides/organizations/hand-out-service-accounts/) to the programs calling Kourou.
- [Storage and download limits](/operate/guides/limits/storage-and-download-limits/) explains how to keep one organization from crowding out the others.
