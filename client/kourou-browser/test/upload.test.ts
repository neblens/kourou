import assert from "node:assert/strict";
import { createHash, randomBytes } from "node:crypto";
import { createServer } from "node:http";
import { test } from "node:test";
import { KourouError, sha256, UploadError, upload } from "../src/index.ts";
import { delays } from "../src/upload.ts";

delays.rateLimit = 0.001;
delays.retry = 0.001;

const mib = 1 << 20;
const later = () => new Date(Date.now() + 3_600_000).toISOString();

async function serve(t, { onChunk = () => {} } = {}) {
	const s = { requests: [], stored: [], received: 0 };
	const server = createServer(async (req, res) => {
		const chunks = [];
		for await (const chunk of req) chunks.push(chunk);
		const body = Buffer.concat(chunks);
		s.requests.push({ url: req.url, headers: req.headers, body });
		if (onChunk(req, res, body, s)) return;
		const [, , to, size] = /^bytes (\d+)-(\d+)\/(\d+)$/
			.exec(req.headers["content-range"])
			.map(Number);
		s.stored.push(body);
		s.received = to + 1;
		if (to + 1 === size) {
			res.writeHead(201, { "content-type": "application/json" });
			res.end("{}");
			return;
		}
		res.writeHead(204, { range: `bytes=0-${to}` });
		res.end();
	});
	await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
	t.after(() => {
		server.closeAllConnections();
		server.close();
	});
	s.url = `http://127.0.0.1:${server.address().port}`;
	return s;
}

const failRefresh = () => Promise.reject(new Error("refresh not expected"));

test("sha256 hashes a file streamed chunk by chunk", async (t) => {
	const big = randomBytes(3 * mib);
	const cases = [
		{
			name: "abc",
			file: new Blob(["abc"]),
			want: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
		},
		{
			name: "multi-chunk",
			file: new Blob([big]),
			want: createHash("sha256").update(big).digest("hex"),
		},
	];
	for (const c of cases) {
		await t.test(c.name, async () => {
			assert.equal(await sha256(c.file), c.want);
		});
	}
});

test("the file arrives whole in chunks of the chosen size from link.received, with no key", async (t) => {
	const s = await serve(t);
	const bytes = randomBytes(80 * mib);
	const from = 10 * mib;

	await upload(
		new Blob([bytes]),
		{ url: `${s.url}/chunks`, expires_at: later(), received: from },
		failRefresh,
		{ chunkSize: 32 * mib },
	);

	assert.deepEqual(
		s.requests.map((r) => [
			r.headers["content-range"],
			r.headers.authorization,
		]),
		[
			[`bytes ${from}-${from + 32 * mib - 1}/${80 * mib}`, undefined],
			[
				`bytes ${from + 32 * mib}-${from + 64 * mib - 1}/${80 * mib}`,
				undefined,
			],
			[`bytes ${from + 64 * mib}-${80 * mib - 1}/${80 * mib}`, undefined],
		],
	);
	assert.ok(Buffer.concat(s.stored).equals(bytes.subarray(from)));
});

test("progress reports the bytes Kourou holds after each chunk, ending at the file size", async (t) => {
	const s = await serve(t);
	const progress: number[] = [];

	await upload(
		new Blob([new Uint8Array(40 * mib)]),
		{ url: `${s.url}/chunks`, expires_at: later() },
		failRefresh,
		{ chunkSize: 32 * mib, onProgress: (received) => progress.push(received) },
	);

	assert.deepEqual(progress, [32 * mib, 40 * mib]);
});

test("a progress callback that throws fails the upload with its own error, never resending a chunk", async (t) => {
	const s = await serve(t);
	const broken = new TypeError("bar is undefined");

	await assert.rejects(
		upload(
			new Blob([new Uint8Array(40 * mib)]),
			{ url: `${s.url}/chunks`, expires_at: later() },
			failRefresh,
			{
				chunkSize: 32 * mib,
				onProgress: () => {
					throw broken;
				},
			},
		),
		(err) => err === broken,
	);
	assert.equal(s.requests.length, 1);
});

test("a chunk whose connection drops is resent from the byte the server reports received", async (t) => {
	const kept = 5 * mib;
	const s = await serve(t, {
		onChunk: (req, _res, body, s) => {
			if (s.requests.length > 1) return false;
			s.stored.push(body.subarray(0, kept));
			s.received = kept;
			req.socket.destroy();
			return true;
		},
	});
	const bytes = randomBytes(40 * mib);
	const link = { url: `${s.url}/chunks`, expires_at: later() };

	await upload(new Blob([bytes]), link, async () => ({
		...link,
		received: s.received,
	}));

	assert.equal(
		s.requests[1].headers["content-range"],
		`bytes ${kept}-${40 * mib - 1}/${40 * mib}`,
	);
	assert.ok(Buffer.concat(s.stored).equals(bytes));
});

test("a link expiring within 5 minutes is refreshed before sending, and the fresh URL used", async (t) => {
	const s = await serve(t);
	const signal = new AbortController().signal;
	const refreshed = [];

	await upload(
		new Blob(["model"]),
		{
			url: `${s.url}/stale`,
			expires_at: new Date(Date.now() + 60_000).toISOString(),
		},
		async (got) => {
			refreshed.push(got);
			return { url: `${s.url}/fresh`, expires_at: later() };
		},
		{ signal },
	);

	assert.deepEqual(refreshed, [signal]);
	assert.deepEqual(
		s.requests.map((r) => r.url),
		["/fresh"],
	);
});

test("a refresh answering stored resolves without sending", async (t) => {
	const s = await serve(t);

	await upload(
		new Blob(["model"]),
		{ url: `${s.url}/chunks`, expires_at: new Date().toISOString() },
		async () => ({
			url: `${s.url}/chunks`,
			expires_at: later(),
			state: "stored",
			received: 5,
		}),
	);

	assert.equal(s.requests.length, 0);
});

test("three failures in a row without progress reject with UploadError", async (t) => {
	const s = await serve(t, {
		onChunk: (_req, res) => {
			res.writeHead(503, { "content-type": "application/json" });
			res.end('{"error":"storage unavailable"}');
			return true;
		},
	});
	const link = { url: `${s.url}/chunks`, expires_at: later() };

	await assert.rejects(
		upload(new Blob(["model"]), link, async () => link),
		(err) =>
			err instanceof UploadError &&
			err.cause instanceof KourouError &&
			err.cause.status === 503,
	);
	assert.equal(s.requests.length, 3);
});

test("aborting an upload stops sending, cancels it in Kourou, and rejects with the abort reason", async (t) => {
	const s = await serve(t);
	const controller = new AbortController();
	let canceled = 0;

	await assert.rejects(
		upload(
			new Blob([new Uint8Array(32 * mib + 1)]),
			{ url: `${s.url}/chunks`, expires_at: later() },
			failRefresh,
			{
				chunkSize: 32 * mib,
				signal: controller.signal,
				onProgress: () => controller.abort(),
				cancel: async () => {
					canceled++;
				},
			},
		),
		(err) => err === controller.signal.reason,
	);
	assert.deepEqual([s.requests.length, canceled], [1, 1]);
});

test("a 400 refusal rejects at once with UploadError wrapping KourouError", async (t) => {
	const s = await serve(t, {
		onChunk: (_req, res) => {
			res.writeHead(400, { "content-type": "application/json" });
			res.end('{"error":"chunk range is invalid"}');
			return true;
		},
	});

	await assert.rejects(
		upload(
			new Blob(["model"]),
			{ url: `${s.url}/chunks`, expires_at: later() },
			failRefresh,
			{
				signal: new AbortController().signal,
				cancel: () => Promise.reject(new Error("cancel not expected")),
			},
		),
		(err) => {
			assert.ok(err instanceof UploadError);
			assert.ok(err.cause instanceof KourouError);
			assert.deepEqual(
				[err.cause.status, err.cause.message, err.cause.retryAfter],
				[400, "chunk range is invalid", 0],
			);
			return true;
		},
	);
	assert.equal(s.requests.length, 1);
});

test("an upload that could leak the file or misuse the API is refused before any request", async (t) => {
	const fetch = t.mock.method(globalThis, "fetch");
	const cases = [
		{
			name: "plain http to a remote host",
			url: "http://example.com/chunks",
			chunkSize: 64 * mib,
		},
		{
			name: "chunk size not offered",
			url: "https://example.com/chunks",
			chunkSize: 10 * mib,
		},
	];
	for (const c of cases) {
		await t.test(c.name, async () => {
			await assert.rejects(
				upload(
					new Blob(["model"]),
					{ url: c.url, expires_at: later() },
					failRefresh,
					{ chunkSize: c.chunkSize },
				),
			);
		});
	}
	assert.equal(fetch.mock.callCount(), 0);
});
