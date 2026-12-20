---
title: Storage and download limits
description: What each organization limit protects, where it starts, when it refuses a request, and how its usage is counted.
sidebar:
  order: 2
---

Every organization shares the install's bucket or directory and its bandwidth, so limits keep one organization from filling the storage or using up the bandwidth of all the others.
Each limit refuses a request before any byte moves, so a client learns at once that a file will not fit, rather than after sending gigabytes.

| Limit                  | Applies to      | Starts at                                                                                                      | Refused with        |
| ---------------------- | --------------- | -------------------------------------------------------------------------------------------------------------- | ------------------- |
| Build file size cap    | Each build file | `API_DEFAULT_MAX_FILE_SIZE`, see [configuration](/operate/guides/custom-deployment/configuration/)             | `413`               |
| Storage limit          | An organization | Unlimited                                                                                                      | `413`               |
| Monthly download limit | An organization | Unlimited                                                                                                      | `429`               |
| Tag storage limit      | A tag           | Unlimited, set by the organization's service accounts                                                          | `413`               |
| Tag download limit     | A tag           | Unlimited, set by the organization's service accounts                                                          | `429`               |
| Pending notifications  | A subscription  | `API_DEFAULT_MAX_PENDING_NOTIFICATIONS`, see [configuration](/operate/guides/custom-deployment/configuration/) | No new notification |
| Replay batch           | A replay        | 1,000, set per organization with `kouadm limits set --replay-notifications`                                    | Fewer queued        |

- A limit of `-1` means unlimited, in the API and in every answer.
- The refusal names the limit it hit.
- Lowering a limit below what is used deletes nothing, and refuses the next upload or download.

## Build file size cap

The cap stops a single file from filling the install, and you can raise it for an organization whose models are larger.

- A build file over its organization's cap is refused with `413`.

## Storage

The storage limit caps what an organization's builds occupy, and also counts the space promised to unfinished uploads, so an upload that starts is sure to fit.

- Storage is checked when an upload starts, against the size the client declares.
- An organization's used storage counts its builds, plus the declared size of each unfinished upload that has not expired.
- An expired upload counts the bytes it received until Kourou sweeps it, which frees its space at once and deletes its parts.
- An upload that would push the organization past its storage limit is refused with `413`.
- A model's used storage counts its own builds and unfinished uploads the same way.
- Canceling an upload, and deleting a build, a version or a model, frees its space at once.

## Tag storage limits

Tag storage limits split an organization's storage between its projects, teams or customers, and the organization's own service accounts set them, so the teams calling Kourou need no extra organization from you.

- A model's used storage counts in full toward each tag it carries.
- An upload is refused when it would pass the limit of any tag its model carries, on top of the organization's limit.
- Any service account of the organization can set or lift a tag's limits, storage and monthly downloads.
- An organization limits at most 1000 tags, a tag counting while either of its limits is set.

## Monthly downloads

The monthly download limit protects the install's bandwidth, so it counts bytes actually sent rather than files.

- Downloaded bytes are counted per UTC calendar month, each in the month it is sent, and a new month starts from 0.
- Every byte of a build sent counts, whether the download is whole (`200`) or a `Range` resume (`206`), and whether it uses a key or a signed link.
- `HEAD` requests and error answers count nothing.
- A `HEAD`, and a `GET` answered `304`, `412` or `416`, are never refused, since only a response that would send bytes is checked.
- A connection cut mid-file counts the bytes Kourou sent, which can exceed what the device received.
- A new download, a `Range` resume included, is refused with `429` once the month's total reaches the limit, with `Retry-After` set to the seconds until the next UTC month.
- A download already running finishes even past the limit, so the month's total can exceed it slightly.
- A limit of `0` refuses every download.
- A tag's monthly download limit applies the same way to the bytes downloaded from the models carrying the tag, counted when each download starts, after the organization's limit, and its refusal names the tag: `monthly download limit reached for tag <key>=<value>: limit of <limit> bytes, <downloaded> downloaded`.
- Totals are saved every few seconds, so the usage you read lags slightly behind, and a crash loses at most that delay's worth of bytes.
- Several devices API replicas add to one total, and the check counts the bytes not yet saved, so only downloads started at the same instant, or on another replica within that delay, can overshoot the limit.
- A save that fails after it may have reached the database drops its bytes and logs them as possibly lost, so a total can undercount but never counts a byte twice.

## Next steps

- [Set an organization's limits](/operate/guides/limits/set-organization-limits/) with `kouadm`.
- [Track usage](/operate/guides/limits/track-usage/) against the limits you set.
