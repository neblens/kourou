---
title: Organization isolation
description: How Kourou keeps your storage private and each organization's models out of reach of the others.
sidebar:
  order: 3
---

## Your storage stays private

Every byte passes through the services API or the devices API, so your bucket or directory is never reachable from outside.

- Postgres and the storage stay on a private network, see the [requirements](/operate/guides/custom-deployment/requirements/#network).
- Organizations share one bucket or directory, each under its own prefix, derived from the authenticated organization and never from the request.
- An organization attached to a [storage location](/operate/guides/storage-locations/attach-a-storage-location/) keeps its build files in that location's bucket instead, while its metadata stays in the install's database.
- A location's endpoint can be a server a client runs, so Kourou treats its answers as untrusted: it follows no redirect, cuts at 64 KiB every answer but a download, and refuses an upload ID longer than 1,024 bytes or an ETag longer than 128.
- Kourou does not check where an endpoint's host name resolves, and accepts a plain `http` endpoint, so declare only one you would let Kourou's processes reach.

## Organizations never see each other

An organization is the unit of isolation, and a client cannot even learn that another organization's resource exists.

- A service account sees and changes only its own organization's resources.
- Another organization's resource answers the same `404` as a missing one.
- A missing, wrong or withdrawn key answers `401` with an empty body.

## Next steps

- [Organizations and service accounts](/operate/guides/organizations/organizations-and-service-accounts/): how to split an install between organizations.
- [Signed links](/operate/security/signed-links/): how devices download without a key.
