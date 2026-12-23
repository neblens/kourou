import assert from "node:assert/strict";
import { createHash, randomBytes } from "node:crypto";
import { createServer } from "node:http";
import { test } from "node:test";
import { gzipSync } from "node:zlib";
import { Client, KourouError, UploadError } from "../src/index.ts";
import { delays } from "../src/rest.ts";

delays.rateLimit = 0.001;
delays.retry = 0.001;

const key = `kou_${"0".repeat(64)}`;
const mib = 1 << 20;
const model = {
	id: "m1",
	name: "detector",
	created_at: "2026-01-01T00:00:00Z",
	tags: {},
	builds: [],
};
const build = {
	id: "b1",
	runtime: "onnxruntime",
	quantization: "int8",
	size: 6 * mib,
	sha256: "0".repeat(64),
	created_at: "2026-01-01T00:00:00Z",
	location: "default",
	encrypted: false,
};

async function serve(t, handler, config = {}) {
	const requests = [];
	const server = createServer(async (req, res) => {
		const chunks = [];
		for await (const chunk of req) chunks.push(chunk);
		const body = Buffer.concat(chunks);
		requests.push({
			method: req.method,
			url: req.url,
			headers: req.headers,
			body,
		});
		handler(req, res, body);
	});
	await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
	t.after(() => {
		server.closeAllConnections();
		server.close();
	});
	const url = `http://127.0.0.1:${server.address().port}`;
	return { url, requests, client: new Client({ url, key, ...config }) };
}

function json(res, status, body, headers = {}) {
	res.writeHead(status, { "content-type": "application/json", ...headers });
	res.end(JSON.stringify(body));
}

const sixMiB = new Blob([randomBytes(6 * mib)]);

test("an ID that could reach another route is refused before any request", async (t) => {
	const api = await serve(t, (_req, res) => json(res, 200, {}));
	const c = api.client;
	const blob = new Blob(["x"]);
	for (const id of ["", ".", "..", [".."]]) {
		const calls = {
			model: () => c.model(id),
			deleteModel: () => c.deleteModel(id),
			addDeclaredBuild: () => c.addDeclaredBuild("m", id, "int8"),
			deleteDeclaredBuild: () => c.deleteDeclaredBuild("m", "onnxruntime", id),
			setTag: () => c.setTag(id, "team", "vision"),
			removeTag: () => c.removeTag("m", id),
			keyStorage: () => c.keyStorage(id),
			tagStorage: () => c.tagStorage({ key: "team", value: id }),
			setTagLimits: () =>
				c.setTagLimits({ key: id, value: "vision" }, { storage_limit: 1 }),
			createVersion: () => c.createVersion(id, "v1"),
			versions: () => c.versions(id),
			version: () => c.version("m", id),
			deleteVersion: () => c.deleteVersion(id, "v"),
			protectVersion: () => c.protectVersion("m", id, true),
			deleteBuild: () => c.deleteBuild("m", "v", id),
			uploadBuild: () =>
				c.uploadBuild("m", id, { runtime: "onnxruntime" }, blob),
			resumeUpload: () => c.resumeUpload("m", "v", id, blob),
			startUpload: () =>
				c.startUpload(id, "v", { runtime: "onnxruntime", sha256: "", size: 1 }),
			uploadLink: () => c.uploadLink("m", "v", id),
			uploadState: () => c.uploadState(id, "v", "b"),
			cancelUpload: () => c.cancelUpload("m", id, "b"),
			download: () => c.download("m", "v", id),
			downloadLink: () => c.downloadLink(id, "v", "b"),
			deleteSubscription: () => c.deleteSubscription(id),
		};
		for (const [name, call] of Object.entries(calls)) {
			await assert.rejects(
				call,
				/invalid id/,
				`${name}(${JSON.stringify(id)})`,
			);
		}
	}
	assert.deepEqual(api.requests, []);
});

test("a client config the SDK cannot use safely is refused", () => {
	const refused = [
		{ name: "http to a remote host", url: "http://kourou.example" },
		{ name: "another scheme", url: "ftp://localhost" },
		{ name: "user", url: "https://me@kourou.example" },
		{ name: "query", url: "https://kourou.example/?a=1" },
		{ name: "empty query", url: "https://kourou.example/?" },
		{ name: "fragment", url: "https://kourou.example/#a" },
		{ name: "not a URL", url: "kourou.example" },
		{ name: "malformed key", url: "https://kourou.example", key: "kou_ABC" },
		{
			name: "unlisted chunk size",
			url: "https://kourou.example",
			chunkSize: 16 * mib,
		},
		...[0, -1, Number.NaN, Number.POSITIVE_INFINITY, 2 ** 31 / 1000].map(
			(timeout) => ({
				name: `timeout ${timeout}`,
				url: "https://kourou.example",
				timeout,
			}),
		),
	];
	for (const { name, ...config } of refused) {
		assert.throws(() => new Client({ key, ...config }), Error, name);
	}
	assert.throws(
		() => new Client({ url: "https://kourou.example", key, chunkSize: mib }),
		/32 MiB, 64 MiB, 128 MiB, 256 MiB/,
	);
});

test("a client config with https, or http to loopback, is accepted", () => {
	for (const url of [
		"https://kourou.example/api/",
		"http://localhost:3100",
		"http://127.0.0.1:3100",
		"http://[::1]:3100",
	]) {
		assert.doesNotThrow(
			() =>
				new Client({
					url,
					key,
					chunkSize: 128 * mib,
					timeout: (2 ** 31 - 1) / 1000,
				}),
			url,
		);
	}
});

test("a 429 with a short Retry-After is waited out and the call succeeds", async (t) => {
	const formats = { uploads: { onnxruntime: ["int8"] } };
	const api = await serve(t, (_req, res) => {
		if (api.requests.length === 1)
			return json(res, 429, {}, { "retry-after": "0" });
		json(res, 200, formats);
	});
	const got = await new Client({ url: `${api.url}/`, key }).formats();
	assert.deepEqual(got, formats);
	assert.deepEqual(
		api.requests.map((r) => r.url),
		["/v1/formats", "/v1/formats"],
	);
});

test("a 429 with a Retry-After over a minute fails at once", async (t) => {
	const api = await serve(t, (_req, res) =>
		json(res, 429, { error: "slow down" }, { "retry-after": "61" }),
	);
	await assert.rejects(api.client.formats(), {
		name: "KourouError",
		status: 429,
		message: "slow down",
		retryAfter: 61,
	});
	assert.equal(api.requests.length, 1);
});

test("a refused key fails with 401 after exactly one request", async (t) => {
	const api = await serve(t, (_req, res) => {
		res.writeHead(401);
		res.end();
	});
	await assert.rejects(api.client.formats(), {
		name: "KourouError",
		status: 401,
	});
	assert.equal(api.requests.length, 1);
	assert.equal(api.requests[0].headers.authorization, `Bearer ${key}`);
});

test("an API error exposes the body's error, or the status text without one", async (t) => {
	const cases = [
		{
			name: "error in body",
			status: 409,
			body: '{"error":"name taken"}',
			message: "name taken",
		},
		{ name: "empty body", status: 404, body: "", message: "Not Found" },
		{
			name: "body not JSON",
			status: 500,
			body: "boom",
			message: "Internal Server Error",
		},
	];
	for (const c of cases) {
		const api = await serve(t, (_req, res) => {
			res.writeHead(c.status);
			res.end(c.body);
		});
		await assert.rejects(api.client.model("m1"), (err) => {
			assert.ok(err instanceof KourouError, c.name);
			assert.equal(err.status, c.status, c.name);
			assert.equal(err.message, c.message, c.name);
			return true;
		});
	}
});

function uploadAPI(onChunk, start = {}) {
	return (req, res, body) => {
		if (req.method === "POST") {
			return json(res, 201, {
				id: "b1",
				state: "uploading",
				size: 6 * mib,
				received: 0,
				url: "/v1/uploads/b1",
				expires_at: new Date(Date.now() + 3600_000).toISOString(),
				upload_expires_at: new Date(Date.now() + 3600_000).toISOString(),
				...start,
			});
		}
		onChunk(req, res, body);
	};
}

test("a creation given an idempotency key sends it on its creation request only", async (t) => {
	const blob = new Blob(["x"]);
	const sha256 = "0".repeat(64);
	const calls = {
		createModel: (c, opts) => c.createModel("detector", [], opts),
		createVersion: (c, opts) => c.createVersion("m1", "v1", opts),
		uploadBuild: (c, opts) =>
			c.uploadBuild("m1", "v1", { runtime: "onnxruntime", sha256 }, blob, opts),
	};
	for (const [name, call] of Object.entries(calls)) {
		for (const idempotencyKey of ["k1", undefined]) {
			const api = await serve(
				t,
				uploadAPI((_req, res) => json(res, 201, build)),
			);
			await call(api.client, { idempotencyKey });
			assert.deepEqual(
				api.requests.map((r) => [r.method, r.headers["idempotency-key"]]),
				name === "uploadBuild"
					? [
							["POST", idempotencyKey],
							["PUT", undefined],
						]
					: [["POST", idempotencyKey]],
				`${name} ${idempotencyKey}`,
			);
		}
	}
});

test("a model created with tags sends them in its body", async (t) => {
	for (const tags of [{ team: "vision", site: "lyon" }, undefined]) {
		const api = await serve(t, (_req, res) => json(res, 201, model));
		await api.client.createModel("detector", [], { tags });
		assert.deepEqual(
			JSON.parse(api.requests[0].body),
			tags
				? { name: "detector", builds: [], tags }
				: { name: "detector", builds: [] },
			JSON.stringify(tags),
		);
	}
});

test("an upload whose start answers received bytes resumes from them", async (t) => {
	const api = await serve(
		t,
		uploadAPI((_req, res) => json(res, 201, build), { received: 2 * mib }),
	);
	const got = await api.client.uploadBuild(
		"m1",
		"v1",
		{ runtime: "onnxruntime" },
		sixMiB,
	);
	assert.deepEqual(got, build);
	assert.deepEqual(
		api.requests
			.filter((r) => r.method === "PUT")
			.map((r) => r.headers["content-range"]),
		[`bytes ${2 * mib}-${6 * mib - 1}/${6 * mib}`],
	);
});

test("an upload whose start answers stored returns the build without sending a chunk", async (t) => {
	const api = await serve(
		t,
		uploadAPI(
			(_req, res) =>
				json(res, 200, {
					id: "v1",
					name: "1.0.0",
					created_at: "2026-01-01T00:00:00Z",
					protected: false,
					builds: [build],
				}),
			{ state: "stored", received: 6 * mib },
		),
	);
	const got = await api.client.uploadBuild(
		"m1",
		"v1",
		{ runtime: "onnxruntime" },
		sixMiB,
	);
	assert.deepEqual(got, build);
	assert.deepEqual(
		api.requests.map((r) => `${r.method} ${r.url}`),
		["POST /v1/models/m1/versions/v1/builds", "GET /v1/models/m1/versions/v1"],
	);
});

test("a cut chunk resumes from the server's Range and the build is returned", async (t) => {
	const blob = sixMiB;
	const received = [];
	const api = await serve(
		t,
		uploadAPI((_req, res, body) => {
			received.push(body);
			if (received.length === 1) {
				res.writeHead(204, { range: `bytes=0-${2 * mib - 1}` });
				return res.end();
			}
			json(res, 201, build);
		}),
	);
	const got = await api.client.uploadBuild(
		"m1",
		"v1",
		{ runtime: "onnxruntime", quantization: "int8" },
		blob,
	);
	assert.deepEqual(got, build);
	const puts = api.requests.filter((r) => r.method === "PUT");
	assert.deepEqual(
		puts.map((r) => [
			r.url,
			r.headers["content-range"],
			r.headers.authorization,
		]),
		[
			["/v1/uploads/b1", `bytes 0-${6 * mib - 1}/${6 * mib}`, undefined],
			[
				"/v1/uploads/b1",
				`bytes ${2 * mib}-${6 * mib - 1}/${6 * mib}`,
				undefined,
			],
		],
	);
	assert.deepEqual(
		received[1],
		Buffer.from(await blob.slice(2 * mib).arrayBuffer()),
	);
	const start = JSON.parse(api.requests[0].body);
	assert.equal(start.size, 6 * mib);
	assert.match(start.sha256, /^[0-9a-f]{64}$/);
});

test("a chunk cut by a dropped connection is resumed from the server's upload state", async (t) => {
	const api = await serve(
		t,
		uploadAPI((req, res) => {
			if (req.method === "GET") {
				return json(res, 200, {
					id: "b1",
					state: "uploading",
					size: 6 * mib,
					received: 2 * mib,
					url: "/v1/uploads/b1",
					expires_at: new Date(Date.now() + 3600_000).toISOString(),
				});
			}
			if (api.requests.length === 2) return req.socket.destroy();
			json(res, 201, build);
		}),
	);
	const got = await api.client.uploadBuild(
		"m1",
		"v1",
		{ runtime: "onnxruntime" },
		sixMiB,
	);
	assert.deepEqual(got, build);
	assert.deepEqual(
		api.requests.map(
			(r) => `${r.method} ${r.url} ${r.headers["content-range"] ?? ""}`,
		),
		[
			"POST /v1/models/m1/versions/v1/builds ",
			`PUT /v1/uploads/b1 bytes 0-${6 * mib - 1}/${6 * mib}`,
			"GET /v1/models/m1/versions/v1/builds/b1/upload ",
			`PUT /v1/uploads/b1 bytes ${2 * mib}-${6 * mib - 1}/${6 * mib}`,
		],
	);
});

test("a 409 asking to wait over a minute fails the upload at once, naming the build", async (t) => {
	const api = await serve(
		t,
		uploadAPI((_req, res) =>
			json(
				res,
				409,
				{ error: "another chunk is in progress" },
				{ "retry-after": "2592000" },
			),
		),
	);
	await assert.rejects(
		api.client.uploadBuild(
			"m1",
			"v1",
			{ runtime: "onnxruntime", sha256: "0".repeat(64) },
			new Blob(["x"]),
		),
		(err) =>
			err instanceof UploadError &&
			err.buildId === "b1" &&
			err.cause instanceof KourouError &&
			err.cause.retryAfter === 2592000,
	);
	assert.equal(api.requests.filter((r) => r.method === "PUT").length, 1);
});

test("a chunk answer outside the chunk fails the upload", async (t) => {
	const api = await serve(
		t,
		uploadAPI((_req, res) => {
			res.writeHead(204, { range: `bytes=0-${7 * mib}` });
			res.end();
		}),
	);
	await assert.rejects(
		api.client.uploadBuild(
			"m1",
			"v1",
			{ runtime: "onnxruntime", sha256: "0".repeat(64) },
			sixMiB,
		),
		(err) =>
			err instanceof UploadError &&
			err.buildId === "b1" &&
			/chunk answered 204/.test(err.message),
	);
});

test("starting an upload that conflicts with one in progress names its build", async (t) => {
	const api = await serve(t, (_req, res) =>
		json(res, 409, {
			error: "a build with this runtime and quantization already exists",
			build_id: "b9",
		}),
	);
	const calls = {
		uploadBuild: () =>
			api.client.uploadBuild(
				"m1",
				"v1",
				{ runtime: "onnxruntime" },
				new Blob(["x"]),
			),
		startUpload: () =>
			api.client.startUpload("m1", "v1", {
				runtime: "onnxruntime",
				sha256: "0".repeat(64),
				size: 1,
			}),
	};
	for (const [name, call] of Object.entries(calls)) {
		await assert.rejects(
			call,
			(err) =>
				err instanceof UploadError &&
				err.buildId === "b9" &&
				err.cause instanceof KourouError,
			name,
		);
	}
});

function linkAPI(t, url) {
	const link = {
		id: "b1",
		state: "uploading",
		size: 6,
		received: 2,
		url,
		expires_at: "2026-01-01T00:00:00Z",
	};
	return serve(t, (_req, res) => json(res, 200, link));
}

const linkCalls = {
	startUpload: (c) =>
		c.startUpload("m1", "v1", {
			runtime: "onnxruntime",
			quantization: "int8",
			sha256: "0".repeat(64),
			size: 6,
			uploadLifetime: 60,
		}),
	uploadLink: (c) => c.uploadLink("m1", "v1", "b1"),
};

test("an upload link handed out for a browser is absolute under the client's URL", async (t) => {
	for (const [name, call] of Object.entries(linkCalls)) {
		const api = await linkAPI(t, "/v1/uploads/b1?signature=abc");
		const got = await call(new Client({ url: `${api.url}/api/`, key }));
		assert.deepEqual(
			got,
			{
				id: "b1",
				state: "uploading",
				size: 6,
				received: 2,
				url: `${api.url}/api/v1/uploads/b1?signature=abc`,
				expires_at: "2026-01-01T00:00:00Z",
			},
			name,
		);
	}
});

test("starting an upload sends the build's runtime, quantization, SHA-256, size and link lifetime", async (t) => {
	const api = await linkAPI(t, "/v1/uploads/b1");
	await linkCalls.startUpload(api.client);
	assert.deepEqual(
		api.requests.map((r) => [r.method, r.url, JSON.parse(r.body)]),
		[
			[
				"POST",
				"/v1/models/m1/versions/v1/builds",
				{
					runtime: "onnxruntime",
					quantization: "int8",
					sha256: "0".repeat(64),
					size: 6,
					upload_lifetime: 60,
				},
			],
		],
	);
});

test("an upload link that is not a path on the API is refused", async (t) => {
	for (const [name, call] of Object.entries(linkCalls)) {
		const api = await linkAPI(t, "https://elsewhere.example/v1/uploads/b1");
		await assert.rejects(call(api.client), /is not a path on the API/, name);
	}
});

test("a download whose bytes do not match its size or SHA-256 errors on read", async (t) => {
	const bytes = Buffer.from("model bytes");
	const sum = createHash("sha256").update(bytes).digest("hex");
	const cases = [
		{
			name: "wrong SHA-256",
			sha: "0".repeat(64),
			length: bytes.length,
			cut: false,
		},
		{
			name: "shorter than Content-Length",
			sha: sum,
			length: bytes.length + 5,
			cut: true,
		},
	];
	for (const c of cases) {
		const api = await serve(t, (req, res) => {
			if (req.method === "POST") {
				return json(res, 200, {
					url: `${api.url}/file`,
					expires_at: "2026-01-01T00:00:00Z",
				});
			}
			res.writeHead(200, {
				"content-length": c.length,
				"kourou-sha256": c.sha,
			});
			if (c.cut) return res.write(bytes, () => res.destroy());
			res.end(bytes);
		});
		const got = await api.client.download("m1", "v1", "b1");
		await assert.rejects(new Response(got.body).arrayBuffer(), Error, c.name);
		assert.equal(api.requests[1].headers.authorization, undefined, c.name);
	}
});

test("a download through a proxy that compresses responses keeps the build's bytes", async (t) => {
	const bytes = Buffer.from("model bytes ".repeat(100));
	const zipped = gzipSync(bytes);
	const api = await serve(t, (req, res) => {
		if (req.method === "POST") {
			return json(res, 200, {
				url: `${api.url}/file`,
				expires_at: "2026-01-01T00:00:00Z",
			});
		}
		const sha = createHash("sha256").update(bytes).digest("hex");
		if (/gzip/.test(req.headers["accept-encoding"] ?? "")) {
			res.writeHead(200, {
				"content-encoding": "gzip",
				"content-length": zipped.length,
				"kourou-sha256": sha,
			});
			return res.end(zipped);
		}
		res.writeHead(200, {
			"content-length": bytes.length,
			"kourou-sha256": sha,
		});
		res.end(bytes);
	});
	const got = await api.client.download("m1", "v1", "b1");
	assert.deepEqual(
		Buffer.from(await new Response(got.body).arrayBuffer()),
		bytes,
	);
});

test("a download link that is not https or http to loopback is refused", async (t) => {
	const refused = [
		"http://devices.example/b1",
		"ftp://127.0.0.1/b1",
		"https://devices.example/b1#x",
	];
	for (const link of refused) {
		const api = await serve(t, (_req, res) =>
			json(res, 200, { url: link, expires_at: "2026-01-01T00:00:00Z" }),
		);
		await assert.rejects(
			api.client.downloadLink("m1", "v1", "b1"),
			/download link/,
			link,
		);
	}
	const accepted = {
		url: "https://devices.example/b1?signature=abc",
		expires_at: "2026-01-01T00:00:00Z",
	};
	const api = await serve(t, (_req, res) => json(res, 200, accepted));
	assert.deepEqual(
		await api.client.downloadLink("m1", "v1", "b1", { lifetime: 60 }),
		accepted,
	);
	assert.deepEqual(JSON.parse(api.requests[0].body), { lifetime: 60 });
});

test("a list follows every page", async (t) => {
	const second = { ...model, id: "m2" };
	const api = await serve(t, (req, res) => {
		const after = new URL(req.url, "http://x").searchParams.get("after");
		json(
			res,
			200,
			after ? { items: [second] } : { items: [model], next: "m1" },
		);
	});
	assert.deepEqual(await api.client.models(), [model, second]);
	assert.deepEqual(
		api.requests.map((r) => r.url),
		["/v1/models?limit=1000", "/v1/models?limit=1000&after=m1"],
	);
});

test("tags are read and limited on the tag key and the tag routes", async (t) => {
	const api = await serve(t, (_req, res) => json(res, 200, {}));
	await api.client.keyStorage("team");
	await api.client.tagStorage({ key: "team", value: "vision" });
	await api.client.setTagLimits(
		{ key: "team", value: "vision" },
		{ storage_limit: 1000 },
	);
	assert.deepEqual(
		api.requests.map((r) => `${r.method} ${r.url}`),
		[
			"GET /v1/tags/team",
			"GET /v1/tags/team/vision",
			"PATCH /v1/tags/team/vision",
		],
	);
});

test("a tag's limits are sent only for the limits given", async (t) => {
	const cases = [
		{ storage_limit: 1000 },
		{ download_limit: -1 },
		{ storage_limit: 0, download_limit: 2000 },
	];
	const api = await serve(t, (_req, res) => json(res, 200, {}));
	for (const limits of cases) {
		await api.client.setTagLimits({ key: "team", value: "vision" }, limits);
	}
	assert.deepEqual(
		api.requests.map((r) => JSON.parse(r.body)),
		cases,
	);
});

test("a tag is set with its limits only when given", async (t) => {
	const api = await serve(t, (_req, res) => json(res, 200, {}));
	await api.client.setTag("m1", "team", "vision");
	await api.client.setTag("m1", "team", "vision", {
		storage_limit: 1000,
		download_limit: -1,
	});
	assert.deepEqual(
		api.requests.map((r) => `${r.method} ${r.url} ${r.body}`),
		[
			'PUT /v1/models/m1/tags/team {"value":"vision"}',
			'PUT /v1/models/m1/tags/team {"value":"vision","storage_limit":1000,"download_limit":-1}',
		],
	);
});

test("a tag's month range is sent only for the months given", async (t) => {
	const api = await serve(t, (_req, res) => json(res, 200, {}));
	await api.client.keyStorage("team", { from: "2026-01", to: "2026-03" });
	await api.client.tagStorage(
		{ key: "team", value: "vision" },
		{ to: "2026-03" },
	);
	assert.deepEqual(
		api.requests.map((r) => r.url),
		[
			"/v1/tags/team?from=2026-01&to=2026-03",
			"/v1/tags/team/vision?to=2026-03",
		],
	);
});

test("the notification retry count is read and set on the notifications route", async (t) => {
	const api = await serve(t, (_req, res) => json(res, 200, { retries: 16 }));
	assert.deepEqual(await api.client.notificationSettings(), { retries: 16 });
	assert.deepEqual(await api.client.setNotificationRetries(16), {
		retries: 16,
	});
	assert.deepEqual(
		api.requests.map((r) => `${r.method} ${r.url} ${r.body}`),
		["GET /v1/notifications ", 'PATCH /v1/notifications {"retries":16}'],
	);
});

test("notifications are replayed to a subscription since an instant", async (t) => {
	const replayed = { queued: 1000, resume_from: "2026-12-18T10:00:00.000Z" };
	const api = await serve(t, (_req, res) => json(res, 200, replayed));
	assert.deepEqual(
		await api.client.replayNotifications(
			"s1",
			new Date("2026-12-01T00:00:00Z"),
		),
		replayed,
	);
	assert.deepEqual(
		api.requests.map((r) => `${r.method} ${r.url} ${r.body}`),
		['POST /v1/subscriptions/s1/replay {"since":"2026-12-01T00:00:00.000Z"}'],
	);
});

test("a list page that does not move forward errors", async (t) => {
	const pages = [
		{ name: "next without items", page: { items: [], next: "m1" } },
		{ name: "next equal to after", page: { items: [model], next: "m1" } },
	];
	for (const c of pages) {
		const api = await serve(t, (_req, res) => json(res, 200, c.page));
		await assert.rejects(api.client.models(), /does not move forward/, c.name);
	}
});

test("a redirect is not followed", async (t) => {
	const api = await serve(t, (_req, res) => {
		res.writeHead(302, { location: "/v1/storage" });
		res.end();
	});
	await assert.rejects(api.client.formats(), {
		name: "KourouError",
		status: 302,
	});
	assert.equal(api.requests.length, 1);
});

test("aborting the signal stops a Retry-After wait", async (t) => {
	const api = await serve(t, (_req, res) =>
		json(res, 429, {}, { "retry-after": "30" }),
	);
	const started = Date.now();
	await assert.rejects(
		api.client.formats({
			signal: AbortSignal.timeout(50),
		}),
		{ name: "TimeoutError" },
	);
	assert.ok(Date.now() - started < 5000);
});

async function timesOut(call, seconds) {
	const started = performance.now();
	await assert.rejects(
		call(),
		(err) => err instanceof DOMException && err.name === "TimeoutError",
	);
	const took = performance.now() - started;
	assert.ok(
		took >= seconds * 1000 - 5 && took < seconds * 1000 + 1000,
		`took ${took} ms, want about ${seconds * 1000} ms`,
	);
}

function fileAPI(onFile) {
	return (req, res) => {
		if (req.method === "POST") {
			return json(res, 200, {
				url: `http://${req.headers.host}/file`,
				expires_at: "2026-01-01T00:00:00Z",
			});
		}
		onFile(req, res);
	};
}

const silent = () => {};

test("a call Kourou does not answer fails at the client's timeout with a TimeoutError", async (t) => {
	const api = await serve(t, silent, { timeout: 0.05 });
	await timesOut(() => api.client.formats(), 0.05);
});

test("a client without a timeout fails at the default one", async (t) => {
	const api = await serve(t, silent);
	const saved = delays.timeout;
	delays.timeout = 0.05;
	t.after(() => {
		delays.timeout = saved;
	});
	await timesOut(() => new Client({ url: api.url, key }).formats(), 0.05);
});

test("a call answered within the client's timeout succeeds", async (t) => {
	const formats = { uploads: { onnxruntime: ["int8"] } };
	const api = await serve(
		t,
		(_req, res) => setTimeout(() => json(res, 200, formats), 50),
		{ timeout: 0.5 },
	);
	assert.deepEqual(await api.client.formats(), formats);
});

test("aborting a call stops it at once with the abort's reason, not the timeout", async (t) => {
	const sha256 = "0".repeat(64);
	const cases = {
		call: { handler: silent, call: (c, signal) => c.formats({ signal }) },
		list: {
			handler: silent,
			call: (c, signal) => c.models(undefined, { signal }),
		},
		"upload chunk": {
			handler: uploadAPI(silent),
			call: (c, signal) =>
				c.uploadBuild(
					"m1",
					"v1",
					{ runtime: "onnxruntime", sha256 },
					new Blob(["x"]),
					{ signal },
				),
		},
		"download body": {
			handler: fileAPI((_req, res) => {
				res.writeHead(200, { "content-length": 10, "kourou-sha256": sha256 });
				res.write("model");
			}),
			call: async (c, signal) =>
				new Response(
					(await c.download("m1", "v1", "b1", { signal })).body,
				).arrayBuffer(),
		},
	};
	for (const [name, { handler, call }] of Object.entries(cases)) {
		const api = await serve(t, handler, { timeout: 5 });
		const stop = new AbortController();
		const reason = new Error("stopped");
		setTimeout(() => stop.abort(reason), 20);
		await assert.rejects(
			call(api.client, stop.signal),
			(err) => (err instanceof UploadError ? err.cause : err) === reason,
			name,
		);
	}
});

test("the client's timeout covers a Retry-After wait", async (t) => {
	const api = await serve(
		t,
		(_req, res) => json(res, 429, {}, { "retry-after": "30" }),
		{ timeout: 0.05 },
	);
	await timesOut(() => api.client.formats(), 0.05);
});

test("the client's timeout bounds a whole list, every page included", async (t) => {
	const api = await serve(
		t,
		(req, res) => {
			const after = Number(
				new URL(req.url, "http://x").searchParams.get("after") ?? 0,
			);
			const page =
				after < 5
					? { items: [model], next: String(after + 1) }
					: { items: [model] };
			setTimeout(() => json(res, 200, page), 30);
		},
		{ timeout: 0.1 },
	);
	await timesOut(() => api.client.models(), 0.1);
});

test("a chunk slower than the client's timeout is still stored", async (t) => {
	const api = await serve(
		t,
		uploadAPI((_req, res) => setTimeout(() => json(res, 201, build), 100)),
		{ timeout: 0.05 },
	);
	const got = await api.client.uploadBuild(
		"m1",
		"v1",
		{ runtime: "onnxruntime", sha256: "0".repeat(64) },
		new Blob(["x"]),
	);
	assert.deepEqual(got, build);
});

test("an upload state refresh that times out is retried and the upload completes", async (t) => {
	let refreshes = 0;
	const api = await serve(
		t,
		uploadAPI(
			(req, res) => {
				if (req.method === "PUT") return json(res, 201, build);
				if (++refreshes === 1) return;
				json(res, 200, {
					id: "b1",
					state: "uploading",
					size: 1,
					received: 0,
					url: "/v1/uploads/b1",
					expires_at: new Date(Date.now() + 3600_000).toISOString(),
				});
			},
			{ expires_at: new Date(0).toISOString() },
		),
		{ timeout: 0.05 },
	);
	const got = await api.client.uploadBuild(
		"m1",
		"v1",
		{ runtime: "onnxruntime", sha256: "0".repeat(64) },
		new Blob(["x"]),
	);
	assert.deepEqual(got, build);
	assert.equal(refreshes, 2);
});

test("a download whose body streams longer than the client's timeout completes", async (t) => {
	const bytes = Buffer.from("model bytes");
	const sha256 = createHash("sha256").update(bytes).digest("hex");
	const api = await serve(
		t,
		fileAPI((_req, res) => {
			res.writeHead(200, {
				"content-length": bytes.length,
				"kourou-sha256": sha256,
			});
			res.write(bytes.subarray(0, 5));
			setTimeout(() => res.end(bytes.subarray(5)), 100);
		}),
		{ timeout: 0.05 },
	);
	const got = await api.client.download("m1", "v1", "b1");
	assert.deepEqual(
		Buffer.from(await new Response(got.body).arrayBuffer()),
		bytes,
	);
});

test("a download whose response never starts fails at the client's timeout", async (t) => {
	const api = await serve(t, fileAPI(silent), { timeout: 0.05 });
	await timesOut(() => api.client.download("m1", "v1", "b1"), 0.05);
});
