---
paths:
  - "server/api/**"
  - "server/admin/**"
  - "server/devices/**"
  - "client/**"
---

# API design

- A path names a resource, never one of its fields or a view of it: no suffix such as `/storage` or `/storage-limit` when the resource's own path can serve it.
- Read a resource, its computed figures included (`used_storage`, `tag_storage`), with `GET` on its own path.
- Change some of a resource's fields with `PATCH` on its own path, the fields in the body, as a version's protection and an organization's limits do.
- Add a path segment only for a distinct resource: its own state or bytes (`/upload`, `/file`) or a collection (`/versions`, `/links`).
