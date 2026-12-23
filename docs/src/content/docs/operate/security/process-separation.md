---
title: Process separation
description: What each of Kourou's three processes holds and never holds, so compromising one exposes as little as possible.
sidebar:
  order: 6
---

The three processes run separately, each with its own database user, so compromising one exposes as little as possible.

| Process       | Faces                          | Holds                                                                                                                                                                                           | Never holds                                                             |
| ------------- | ------------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------- |
| Services API  | Your software, with a key      | Write access to the storage, the link private key                                                                                                                                               | Organizations, limits or service accounts                               |
| Devices API   | Devices, on the public network | Read-only storage access, the link public key                                                                                                                                                   | Any table but the migration history, the link private key, write access |
| Admin process | Operators, with a certificate  | Organizations, limits and service accounts, a list-only storage key or a read-only mount of the storage directory, and, with encryption, a key service token that can encrypt and never decrypt | Write access to the install's storage, link keys, the model tables      |

The admin process uses its storage access only for the install diagnostic, and never touches the storage at startup. On S3 its list-only key reads no file, but on the folder driver its read-only mount can read every build file, so an attacker inside the admin process can read your clients' models.
A list-only S3 key (`s3:ListBucket`) cannot read a file, but a read-only mount of an `fs` storage directory can, so mount it only into the admin process you run.

The admin process receives the key pairs of a [storage location](/operate/guides/storage-locations/declare-a-storage-location/), the read-write one included, and stores them with a database user that cannot read them back.
The services API can read only its own pair of each location, and the devices API only its read-only one.

## Next steps

- [Set up the database](/operate/guides/custom-deployment/set-up-the-database/) with one login per process.
- [Requirements](/operate/guides/custom-deployment/requirements/#network): which process faces which network.
