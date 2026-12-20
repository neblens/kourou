---
title: Storage and download limits
description: Which limits can refuse your uploads and downloads, what counts toward each, and when a refused request can succeed again.
sidebar:
  order: 3
---

Each limit refuses a request before any byte moves, so you learn at once that a file will not fit, rather than after sending gigabytes.

| Limit                  | Applies to                  | Set by                                   | Refused with |
| ---------------------- | --------------------------- | ---------------------------------------- | ------------ |
| Build file size cap    | Each build file             | Your operator                            | `413`        |
| Storage limit          | Your organization           | Your operator                            | `413`        |
| Tag storage limit      | The models carrying one tag | Any service account of your organization | `413`        |
| Monthly download limit | Your organization           | Your operator                            | `429`        |
| Tag download limit     | The models carrying one tag | Any service account of your organization | `429`        |

- A limit of `-1` means unlimited, in every request and answer.
- The refusal's sentence names the limit it hit, and for a storage limit the bytes left.
- A limit lowered below what is used deletes nothing, and refuses the next upload or download.

## Storage

Storage counts the space promised to unfinished uploads, so an upload that starts is sure to fit.

- Storage is checked when an upload starts, against the size you declare.
- Used storage counts the stored builds, plus the declared size of each unfinished upload that has not expired.
- An expired upload counts the bytes it received until Kourou sweeps it, which frees its space.
- An upload that would push your organization past its limit is refused with `413`.
- Canceling an upload, and deleting a build, a version or a model, frees its space at once.
- Read the totals [for your organization](/use/reference/api/storage/get-organization-storage/), [per value of a tag key](/use/reference/api/storage/get-a-tag-key/) or [per model carrying one tag](/use/reference/api/storage/get-a-tag/).

## Tag storage limits

Tag storage limits split your organization's storage between projects, teams or customers, without your operator creating more organizations.

- A model's used storage counts in full toward each tag it carries.
- An upload is refused when it would pass the limit of any tag its model carries, on top of your organization's limit.
- Setting a tag on a model is never refused for its storage limit, even when that tag is over it: the next upload is.
- A tag's limit stays set after you remove the tag from every model.
- Your organization limits at most 1000 tags, a tag counting while either of its limits is set.

## Monthly downloads

The monthly download limit protects your install's bandwidth, so it counts bytes sent, not files.

- Bytes count per UTC calendar month, and a new month starts from 0.
- Every byte of a build sent counts, whether the download is whole (`200`) or a resume (`206`), through a device's link or your own tools.
- `HEAD` requests and error answers count nothing, and a `HEAD` or a `GET` answered `304`, `412` or `416` is never refused.
- A connection cut mid-file counts the bytes Kourou sent, which can exceed what the device received.
- Once the month's total reaches the limit, a new download or resume is refused with `429`, its `Retry-After` header set to the seconds until the next UTC month.
- A download already running finishes, even past the limit.
- A limit of `0` refuses every download.
- The refusal reads `monthly download limit reached: limit of <limit> bytes, <downloaded> downloaded`, and only your operator can raise the limit.

## Tag download limits

A tag's monthly download limit caps the bytes downloaded from the builds of the models carrying that tag, so one project or customer cannot spend your organization's whole monthly limit.

- A tag counts the bytes of every download of a model that carries it when the download starts, per UTC calendar month, and a new month starts from 0.
- A new download of a build is refused with `429` when any tag its model carries has reached its limit, its `Retry-After` header set to the seconds until the next UTC month.
- Your organization's monthly download limit is checked first, on top of each tag's.
- Only a `GET` answered `200` or `206` is refused: a `HEAD`, a `GET` answered `304`, and a download already running are never refused.
- A limit of `0` refuses every download of those models.
- The refusal reads `monthly download limit reached for tag <key>=<value>: limit of <limit> bytes, <downloaded> downloaded`.
- Counts are kept in memory and saved every few seconds, so across several servers a limit is slightly soft and can be passed by a few downloads started together.
- Setting a tag on a model is never refused for its download limit, and a tag's limit stays set after you remove the tag from every model.
- Setting both limits of a tag to `-1` frees its place among the 1000 tags your organization limits.
- Set the limits with [set tag limits](/use/reference/api/storage/set-tag-limits/), and read each tag's limit and monthly downloads in [get a tag](/use/reference/api/storage/get-a-tag/).

## Next steps

- [Track storage with tags](/use/guides/track-storage-with-tags/): tag models and cap each tag's storage and monthly downloads.
- [Upload a build](/use/guides/upload-a-build/): what a refused upload looks like.
- [API conventions](/use/reference/api-conventions/#reading-an-error): every status and what to do about it.
