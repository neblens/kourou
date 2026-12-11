---
title: Process separation
description: What each of Kourou's three processes holds and never holds, so compromising one exposes as little as possible.
sidebar:
  order: 6
---

The three processes run separately, each with its own database user, so compromising one exposes as little as possible.

| Process       | Faces                          | Holds                                             | Never holds                                                             |
| ------------- | ------------------------------ | ------------------------------------------------- | ----------------------------------------------------------------------- |
| Services API  | Your software, with a key      | Write access to the storage, the link private key | Organizations, limits or service accounts                               |
| Devices API   | Devices, on the public network | Read-only storage access, the link public key     | Any table but the migration history, the link private key, write access |
| Admin process | Operators, with a certificate  | Organizations, limits and service accounts        | Storage credentials, link keys, models                                  |

## Next steps

- [Set up the database](/operate/guides/custom-deployment/set-up-the-database/) with one login per process.
- [Requirements](/operate/guides/custom-deployment/requirements/#network): which process faces which network.
