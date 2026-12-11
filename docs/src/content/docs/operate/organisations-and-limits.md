---
title: Organisations and limits
description: What an operator manages in Kourou, and how each limit an operator sets is counted.
---

This page is for operators: it defines what you manage with `kouadm`, and when each limit you set refuses a request.

## Organisations

An organisation is a company or a team using your install, and the unit of isolation.

- An install starts with one `default` organisation, so a single company needs no setup.
- An organisation never sees another one's data, not even to learn that something exists.
- Organisations are never deleted, and their names need not be unique.

## Service accounts

A service account is the identity a client calls with, holding its own key.

- You create it in one organisation, and its key is shown once, then kept only as a hash.
- It sees and changes only its organisation's models.
- You can withdraw it at any time: its key and every link it minted stop working, and what it created stays with the organisation.

## Limits

You set three limits per organisation, and each refuses a request before any byte moves, so a client learns at once that a file will not fit rather than after sending gigabytes.

| Limit                  | Applies to      | Starts at                | Refused with |
| ---------------------- | --------------- | ------------------------ | ------------ |
| Build file size cap    | Each build file | The install-wide default | `413`        |
| Storage limit          | An organisation | Unlimited                | `413`        |
| Monthly download limit | An organisation | Unlimited                | `429`        |

A limit of `-1` means unlimited, in the API and in every answer.

### Build file size cap

The cap stops a single file from filling the install, and you can raise it for an organisation whose models are larger.

- The install-wide cap is set in the [configuration](/operate/reference/configuration/), and an organisation can get its own.
- A build file over its organisation's cap is refused with `413`, naming the cap.

### Storage

Kourou checks storage when an upload starts, using the size the client declares, so used storage counts space that is promised as well as space that is filled.

- An organisation's used storage counts its builds, plus the declared size of each unfinished upload that has not expired.
- An expired upload counts the bytes it received until Kourou sweeps it.
- An upload that would push the organisation past its storage limit is refused, naming the limit.
- Cancelling an upload, and deleting a build, a version or a model, frees its space at once.
- Lowering a limit below what is used deletes nothing, and refuses the next upload.

### Tag storage limits

The teams calling Kourou can share their organisation's storage between projects, teams or customers with tag limits, without asking you for more organisations.

- A model's used storage counts in full toward each tag it carries.
- An upload is refused when it would pass the limit of any tag its model carries, on top of the organisation's limit.
- Any service account of the organisation can set or lift a tag's limit, and an organisation limits at most 1000 tags.

### Monthly downloads

The monthly download limit keeps one organisation from using up the install's bandwidth, so it counts bytes actually sent and is checked when a download starts.

- Downloaded bytes are counted per UTC calendar month, and a new month starts from 0.
- Every byte of a build sent counts, whether the download is whole or a `Range` resume.
- `HEAD` requests and error answers count nothing.
- A connection cut mid-file counts the bytes Kourou sent, which can exceed what the device received.
- A new download, a `Range` resume included, is refused with `429` once the month's total reaches the limit, with `Retry-After` set to the seconds until the next UTC month.
- A download already running finishes even past the limit, so the month's total can exceed it slightly.
- A limit of `0` refuses every download.
- Totals are saved every few seconds, so the usage you read lags slightly behind.

## Next steps

- [Manage organisations](/operate/guides/manage-organisations/): create them, set their limits and register service accounts.
