# @kourou/browser

The browser SDK for [Kourou](https://kourou.neblens.com), which stores your trained models and serves their builds to embedded devices from your own cloud.
It lets a web page upload a build of any size straight to Kourou through the signed upload link your backend hands it, so the page never holds a service account key.

- Written in TypeScript, with its types included.
- One runtime dependency, `@noble/hashes`, to hash a multi-GB file without loading it into memory.

## Install

```sh
pnpm add @kourou/browser
# or: npm install @kourou/browser, yarn add @kourou/browser, bun add @kourou/browser
```

## Quick start

The page hashes the file, asks your backend to start the upload, then sends the file:

```ts
import { sha256, upload } from "@kourou/browser";

const file = input.files[0];
const link = await fetch("/your/uploads", {
	method: "POST",
	headers: { "content-type": "application/json" },
	body: JSON.stringify({ size: file.size, sha256: await sha256(file) }),
}).then((r) => r.json());

await upload(file, link, () =>
	fetch(`/your/uploads/${link.id}`).then((r) => r.json()),
);
```

Your backend calls `client.startUpload` from [`@kourou/client`](https://www.npmjs.com/package/@kourou/client) with its key, keeps the build id, and answers the link.
It answers the refresh route from `client.uploadLink`, so the page gets a fresh link before the current one expires, and learns how much Kourou already holds after a cut.

## Before you start

- Your Kourou operator must list the page's origin in `API_UPLOAD_ORIGINS`, or the browser blocks every chunk.
- The upload lives as long as the page: a closed or reloaded page stops it, and your backend resumes or cancels it with the build id.

## Uploads

- `upload` sends the file in chunks of 64 MiB, or of the `chunkSize` you pass: 32, 64, 128 or 256 MiB.
- It resumes a cut chunk on its own, sending only the bytes Kourou is missing.
- It refuses a link that is not `https`, except to `localhost`.
- It resolves once Kourou holds the whole file.
- `onProgress` receives the bytes Kourou holds after each chunk, ending at the file's size, so a progress bar moves one chunk at a time:

```ts
await upload(file, link, refresh, {
	onProgress: (received) => (bar.value = received / file.size),
});
```

## Errors and cancellation

- When an upload fails, `upload` rejects with an `UploadError`, whose `cause` is a `KourouError` when Kourou refused it.
- A `KourouError` carries the HTTP `status`, Kourou's `message`, and `retryAfter` in seconds.
- `sha256` and `upload` take an `AbortSignal` that stops them, waits included.
- To cancel an upload, pass a `cancel` function asking your backend to call `cancelUpload` from `@kourou/client`, then abort: `upload` stops sending, awaits `cancel`, and rejects with the signal's reason, or with `cancel`'s error if it fails.
- An aborted upload always rejects with the signal's reason, never an `UploadError`, so the page tells a user's cancel from a failure.
- An abort that lands as the last chunk is stored makes `cancelUpload` answer `409`, so `cancel` rejects and the page learns the build was stored.
- An error thrown by `onProgress` rejects the upload as is, without resending a chunk.
- A failed upload never calls `cancel`, so your backend can still resume it.

```ts
const controller = new AbortController();
cancelButton.onclick = () => controller.abort();

await upload(file, link, refresh, {
	signal: controller.signal,
	cancel: async () => {
		await fetch(`/uploads/${buildId}`, { method: "DELETE" });
	},
});
```

## License

MIT
