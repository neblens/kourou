---
title: Client conventions
description: What every kourou command, the Go SDK and the Node SDK share, their profiles, sizes, output, errors and the work they do for you.
---

The `kourou` CLI, the Go SDK and the Node SDK call the services API with your service account key, and each action page of the API reference shows the command and the method for its route.
Run `kourou help <command>` for a command's flags, and `go doc github.com/neblens/kourou/client/kourou` for every Go SDK method.
The Node SDK is `@kourou/client`: it needs Node.js 24 or later, runs on a server only, and ships its TypeScript types.
Its methods are the Go SDK's in camelCase, such as `client.uploadBuild`, and each takes an optional last argument `{ signal }`, an `AbortSignal` that stops the call, the counterpart of Go's context.
A web page sends a file with `@kourou/browser`, see [Upload a build from a browser](/use/guides/upload-a-build-from-a-browser/).

## Profiles

A profile is a folder holding the services API's URL and a service account key, which `kourou profiles add` writes.

| Flag or variable   | Meaning                                                                            |
| ------------------ | ---------------------------------------------------------------------------------- |
| `--profile <name>` | Use this profile instead of the default one                                        |
| `--home <dir>`     | Read and write the profiles in this folder instead of `$KOUROU_HOME`               |
| `$KOUROU_HOME`     | The folder holding the profiles, `kourou` in your user config directory by default |

- `kourou profiles use <name>` makes a profile the default, and every command without `--profile` uses it.
- `kourou profiles add` refuses to read the key from a terminal, so it never lands in your shell history, and never overwrites a profile.
- `_default` is never a profile name, since it is the file naming the default profile.
- The SDKs read no profile: pass the URL and the key to `kourou.New`, or to `new Client` in Node, from your own configuration.

## Sizes

- A size is a number of bytes, or a number followed by `KB`, `MB`, `GB` or `TB`, in powers of 1000, or `KiB`, `MiB`, `GiB` or `TiB`, in powers of 1024.
- `--storage` and `--download` of `kourou tags set` and `kourou tags set-limits` also take `unlimited`, and the SDKs and the API take `-1` for it.
- Tables print sizes in powers of 1024, so `10GB` shows as `9.3 GiB`.
- JSON and the SDKs give every size in bytes.
- The Node SDK takes every duration in seconds, such as a download link's lifetime, and gives `retryAfter` in seconds.

## Output

- A command prints a table, or JSON with `--json`, with the fields of its route's response.
- A list command and its SDK calls fetch every page themselves, so they always return every item.
- Times are in UTC, as RFC 3339.
- A command that changes something and returns no body, such as `kourou tags set`, prints nothing on success.
- Put an argument starting with `-` after `--`, as in `kourou versions create <model_id> -- -name`.
- `kourou --version` prints its release tag, such as `kourou version v1.2.0`, or `kourou version dev` for a build from source.

## Errors

A failed command prints one sentence to standard error and exits with status `1`.
The SDK returns the same sentence in a `*kourou.Error`:

| Field        | Meaning                                                                                 |
| ------------ | --------------------------------------------------------------------------------------- |
| `Status`     | The HTTP status, such as `409`                                                          |
| `Message`    | The API's sentence, or the status text, such as `Unauthorized`, when the body has none  |
| `RetryAfter` | The `Retry-After` header's wait, `0` when absent                                        |
| `BuildID`    | The ID of the upload in progress, on the `409` that starting a duplicate upload answers |

A failed upload returns a `*kourou.UploadError` instead, wrapping its cause, with the build's ID in `BuildID` for `ResumeUpload` or `CancelUpload`, and the CLI prints the commands that resume or cancel it.

The Node SDK throws the same two errors as classes, with camelCase fields:

| Class         | Fields                                                                                         |
| ------------- | ---------------------------------------------------------------------------------------------- |
| `KourouError` | `status`, `message`, `retryAfter` in seconds, and `buildId`, as in the table above             |
| `UploadError` | `buildId` for `resumeUpload` or `cancelUpload`, and `cause`, the error that stopped the upload |

A call that outlasts its [delay](#what-the-cli-and-the-sdk-do-for-you) fails with the platform's own error, never a `*kourou.Error` or a `KourouError`:

| Cause                                | Go                                          | Node                                         |
| ------------------------------------ | ------------------------------------------- | -------------------------------------------- |
| The delay ran out                    | `errors.Is(err, context.DeadlineExceeded)`  | a `DOMException` named `TimeoutError`        |
| You canceled the context or `signal` | `errors.Is(err, context.Canceled)`          | the signal's reason, such as an `AbortError` |
| Kourou refused the call              | a `*kourou.Error`, test it with `errors.As` | a `KourouError`                              |

A creation that timed out may or may not have happened: repeat it with the same [idempotency key](/use/reference/api-conventions/#retrying-a-creation) to get the object the first call created, never a second one.

To give one call a shorter delay, pass your own deadline with it, and whichever ends first, yours or the client's, stops the call:

- In Go, call it with a context that has its own deadline, such as `context.WithTimeout(ctx, 5*time.Second)`, and canceling that context still stops the call at once.
- In Node, combine your `AbortController` and a timeout into one signal with `AbortSignal.any`:

```ts
const stop = new AbortController();
const models = await client.models(undefined, {
	signal: AbortSignal.any([stop.signal, AbortSignal.timeout(5_000)]),
});
```

- Your timeout and the client's delay both throw a `TimeoutError`, while aborting the controller throws its reason, so test `stop.signal.aborted` to tell a cancel from a timeout.
- A call that needs longer than the client's delay needs a client with a larger one, since a context or a signal only ends a call earlier.

[API conventions](/use/reference/api-conventions/#reading-an-error) lists every status and what to do about it.

## What the CLI and the SDK do for you

- They refuse a plain `http` URL, except to `localhost`, `127.0.0.1` or `::1`, so a key never crosses a network in clear.
- They refuse a URL carrying a user, a query or a fragment.
- They never follow a redirect, so point them at the services API itself.
- They resume a cut upload on their own, sending only the bytes Kourou is missing.
- They send an [idempotency key](/use/reference/api-conventions/#retrying-a-creation) when you give one, with `--idempotency-key <key>` on `kourou models create`, `kourou versions create` and `kourou builds upload`, `client.WithIdempotencyKey(key)` in Go, and `idempotencyKey` in the options of `createModel`, `createVersion`, `startUpload` and `uploadBuild` in Node.
- An upload started again with a key Kourou already holds resumes from the bytes received, or returns the stored build without sending a byte.
- `kourou models create` takes `--tag key=value`, repeatable and split on the first `=`, as `CreateModel` takes tags in Go and `createModel` a `tags` option in Node.
- They check a download's size and SHA-256 as they read it, and the CLI writes the file only once both match.
- They never send the key on a signed link.
- They wait out a short `Retry-After` and retry a few times, and return a long one at once.
- The SDKs refuse an empty, `.` or `..` ID before sending anything.
- A download link an SDK returns is checked to be `https`, or `http` to loopback, with no userinfo or fragment, and is otherwise returned unchanged, since it names the devices API.
- Canceling the context, or aborting the `signal` in Node, always stops a `Retry-After` wait, chunks and downloads included.
- They end every call after 30 seconds by default, a call being every page of a listing and every `Retry-After` wait and retry after a `429`.
- Set the delay once: `Timeout` in `kourou.Config`, a `time.Duration` where `0` means the 30 seconds and a negative value is refused by `kourou.New`, or `timeout` in the options of `new Client`, in seconds.
- `new Client` throws for a `timeout` of `0`, a negative value, `NaN`, `Infinity` or more than `2147483.647`.
- The `kourou` CLI always uses the 30 seconds, with no flag.
- The delay never bounds an upload's chunks or a download's body, only the calls before them, so a slow chunk is still stored and a slow body still read.
- An upload retries a state refresh that timed out, as it does a dropped connection.
- The Node SDK takes an upload as a `Blob`, from `fs.openAsBlob(path)` or `new Blob([buffer])`, and `download()` returns `{ body, size, sha256 }`, whose `body` is a `ReadableStream` checked as it streams.
