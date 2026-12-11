---
title: Generate the link key pair
description: Generate the ML-DSA-44 key pair that signs and checks download links.
sidebar:
  order: 4
---

Generates the ML-DSA-44 key pair that signs [download links](/operate/security/signed-links/). It works offline, prints nothing on success, and refuses to overwrite a file that already exists.

```sh
kouadm certs link-keys <dir>
```

## Arguments

| Argument or flag | Required | Description                                   |
| ---------------- | -------- | --------------------------------------------- |
| `<dir>`          | yes      | The folder to write into, created if missing. |

## Example

```sh
kouadm certs link-keys ./link-keys
```

## Output

| File               | Mode | Content                                                              |
| ------------------ | ---- | -------------------------------------------------------------------- |
| `link-signing.key` | 0600 | The private key, for the services API's `API_LINK_SIGNING_KEY` only. |
| `link-signing.pub` | 0644 | The public key, for the devices API's `DEVICES_LINK_PUBLIC_KEY`.     |

## Errors

| Message                                                           | When                                 |
| ----------------------------------------------------------------- | ------------------------------------ |
| `<dir>/link-signing.key already exists, refusing to overwrite it` | The folder already holds a key pair. |

Every other error follows the [client conventions](/operate/reference/client/conventions/#errors).
