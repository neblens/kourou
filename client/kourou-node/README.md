# @kourou/client

The Node.js SDK for [Kourou](https://kourou.neblens.com), which stores your trained models and serves their builds to embedded devices from your own cloud.
It calls the services API of your Kourou install with a service account key: register models, upload builds of any size, and hand out signed download links to your devices.

- Written in TypeScript, with its types included.
- No runtime dependencies: it uses Node's own `fetch`, streams and `crypto`.
- Requires Node.js 24 or later.

> **Run the SDK on a server only**, never in a browser: the service account key would reach every visitor; a browser uploads with `@kourou/browser` instead.

## Install

```sh
pnpm add @kourou/client
# or: npm install @kourou/client, yarn add @kourou/client, bun add @kourou/client
```

## Quick start

Your Kourou operator gives you the URL of the services API and a service account key.

```ts
import { openAsBlob } from "node:fs";
import { Client } from "@kourou/client";

const client = new Client({
	url: process.env.KOUROU_URL!,
	key: process.env.KOUROU_KEY!,
});

// Register a model and the builds it accepts, then a version of it.
const model = await client.createModel("Defect detector", [
	{ runtime: "onnxruntime", quantizations: ["fp32", "int8"] },
]);
const version = await client.createVersion(model.id, "1.0.0");

// Upload a build: the SDK hashes the file and sends it in chunks.
const build = await client.uploadBuild(
	model.id,
	version.id,
	{ runtime: "onnxruntime", quantization: "int8" },
	await openAsBlob("defect-detector.onnx"),
);

// Hand a device a signed link, valid for 15 minutes, that needs no key.
const link = await client.downloadLink(model.id, version.id, build.id, {
	lifetime: 15 * 60,
});
console.log(link.url, link.expires_at);
```

## Uploads

`uploadBuild` takes a `Blob`: `openAsBlob(path)` from `node:fs` streams a file from disk, and `new Blob([buffer])` wraps bytes already in memory.

- The SDK sends the file in chunks of 64 MiB, or of the `chunkSize` you pass to `new Client`: 32, 64, 128 or 256 MiB.
- It resumes a cut chunk on its own, sending only the bytes Kourou is missing.
- When an upload still fails, it throws an `UploadError` whose `buildId` lets you resume or cancel it later:

```ts
import { UploadError } from "@kourou/client";

try {
	await client.uploadBuild(modelId, versionId, newBuild, file);
} catch (err) {
	if (!(err instanceof UploadError)) throw err;
	await client.resumeUpload(modelId, versionId, err.buildId, file);
	// or: await client.cancelUpload(modelId, versionId, err.buildId);
}
```

To upload from a browser, open the upload here and send its signed link to the page, which sends the file with `@kourou/browser` and no key:

```ts
const { id, url } = await client.startUpload(modelId, versionId, {
	runtime: "onnxruntime",
	quantization: "int8",
	sha256, // the file's SHA-256 in hex, computed by the page
	size,
});
// Later, for a page resuming or whose link expired:
const {
	state,
	received,
	url: fresh,
} = await client.uploadLink(modelId, versionId, id);
```

## Downloads

`download` returns the build as a stream, checked against its size and SHA-256 as you read it:

```ts
import { createWriteStream } from "node:fs";
import { Readable } from "node:stream";
import { pipeline } from "node:stream/promises";

const file = await client.download(modelId, versionId, buildId);
await pipeline(Readable.fromWeb(file.body), createWriteStream("model.onnx"));
```

A read error means the bytes do not match the build, so discard the file.

## Errors and cancellation

- A refusal from the API throws a `KourouError` with the HTTP `status`, the API's `message`, and `retryAfter` in seconds.
- Every call fails after the `timeout` you pass to `new Client`, in seconds, or after 30 seconds without one.
- The timeout covers the whole call, every page of a list and every `Retry-After` wait included.
- It leaves out the chunks of an upload and the body of a download, which take as long as the file needs.
- A call past its timeout throws a `DOMException` named `TimeoutError`, never a `KourouError`.
- Every method takes an optional last argument `{ signal }`, an `AbortSignal` that stops the call earlier, waits included, and throws the signal's own `reason`.
- To cancel a call and give it a shorter timeout, combine an `AbortController` and `AbortSignal.timeout` with `AbortSignal.any`, and whichever ends first, yours or the client's, stops the call.
- A call that needs longer than the client's `timeout` needs a client with a larger one, since a signal only ends a call earlier:

```ts
const client = new Client({ url, key, timeout: 10 });
const stop = new AbortController();
try {
	await client.models(undefined, {
		signal: AbortSignal.any([stop.signal, AbortSignal.timeout(5_000)]),
	});
} catch (err) {
	if (err instanceof KourouError) console.error("refused", err.status);
	else if (err instanceof DOMException && err.name === "TimeoutError")
		console.error("Kourou did not answer in time");
	else if (stop.signal.aborted) console.error("stopped");
	else throw err;
}
```

## What the SDK does for you

- It fetches every page of a list, so `models()` returns every model.
- It waits out a short `Retry-After` and retries a few times, and fails at once on one over a minute.
- It refuses a plain `http` URL except to `localhost`, so the key never crosses a network in clear.
- It never follows a redirect, and never sends the key on a signed link.
- It sends the `idempotencyKey` you pass to `createModel`, `createVersion`, `startUpload` or `uploadBuild`, so repeating a creation cut short returns the object already created rather than a second one.
- It resumes a repeated `uploadBuild` from the bytes Kourou already holds, and returns the build at once if it is already stored.
- It sends the `tags` you pass to `createModel`, so a model is tagged from its creation.

## Methods

| Area            | Methods                                                                                    |
| --------------- | ------------------------------------------------------------------------------------------ |
| Models          | `createModel`, `models`, `model`, `deleteModel`, `addDeclaredBuild`, `deleteDeclaredBuild` |
| Tags            | `setTag`, `removeTag`, `setTagLimit`                                                       |
| Storage         | `storage`, `keyStorage`, `tagStorage`                                                      |
| Versions        | `createVersion`, `versions`, `version`, `deleteVersion`                                    |
| Builds          | `uploadBuild`, `resumeUpload`, `uploadState`, `cancelUpload`, `deleteBuild`                |
| Browser uploads | `startUpload`, `uploadLink`                                                                |
| Downloads       | `downloadLink`, `download`                                                                 |
| Formats         | `formats`                                                                                  |
| Subscriptions   | `createSubscription`, `listSubscriptions`, `deleteSubscription`                            |
| Notifications   | `notificationSettings`, `setNotificationRetries`                                           |

## Documentation

- [Quickstart](https://kourou.neblens.com/use/quickstart/): store a model, upload a build and download it in about ten minutes.
- [Set up a client](https://kourou.neblens.com/use/guides/set-up-a-client/), [upload a build](https://kourou.neblens.com/use/guides/upload-a-build/) and [send a build to a device](https://kourou.neblens.com/use/guides/send-a-build-to-a-device/).
- [Client conventions](https://kourou.neblens.com/use/reference/client-conventions/) and [API conventions](https://kourou.neblens.com/use/reference/api-conventions/); each action page of the API reference shows its Node call.

## License

MIT
