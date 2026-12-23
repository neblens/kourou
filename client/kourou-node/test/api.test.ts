import assert from "node:assert/strict";
import { createHash, randomBytes, randomUUID } from "node:crypto";
import { test } from "node:test";
import { Client, KourouError } from "../src/index.ts";

function env(name) {
	const value = process.env[name];
	if (!value) throw new Error(`${name} is not set`);
	return value;
}

const url = env("KOUROU_TEST_URL");
const key = env("KOUROU_TEST_KEY");
const revokedKey = env("KOUROU_TEST_REVOKED_KEY");
const c = new Client({ url, key });
const onnxInt8 = { runtime: "onnxruntime", quantization: "int8" };
const onnxDeclared = [{ runtime: "onnxruntime", quantizations: ["int8"] }];

function sha256(bytes) {
	return createHash("sha256").update(bytes).digest("hex");
}

async function newVersion() {
	const m = await c.createModel(randomUUID(), onnxDeclared);
	const v = await c.createVersion(m.id, "v1");
	return [m.id, v.id];
}

async function startUpload(modelId, versionId, bytes) {
	const res = await fetch(
		`${url}/v1/models/${modelId}/versions/${versionId}/builds`,
		{
			method: "POST",
			headers: {
				authorization: `Bearer ${key}`,
				"content-type": "application/json",
			},
			body: JSON.stringify({
				...onnxInt8,
				sha256: sha256(bytes),
				size: bytes.length,
			}),
		},
	);
	const text = await res.text();
	assert.equal(res.status, 201, text);
	return JSON.parse(text).id;
}

test("a build uploaded in chunks downloads byte for byte", async () => {
	const [modelId, versionId] = await newVersion();
	const bytes = randomBytes(6 << 20);
	const sum = sha256(bytes);
	const b = await c.uploadBuild(
		modelId,
		versionId,
		onnxInt8,
		new Blob([bytes]),
	);
	assert.deepEqual([b.size, b.sha256], [bytes.length, sum]);
	const file = await c.download(modelId, versionId, b.id);
	const got = Buffer.from(await new Response(file.body).arrayBuffer());
	assert.deepEqual([file.size, file.sha256], [bytes.length, sum]);
	assert.ok(got.equals(bytes));
});

test("the organization's storage names its location and region", async () => {
	const { location, region } = await c.storage();
	assert.deepEqual([location, region], ["default", "us-east-1"]);
});

test("uploading a runtime and quantization the model does not declare fails with the API's reason", async () => {
	const [modelId, versionId] = await newVersion();
	await assert.rejects(
		c.uploadBuild(
			modelId,
			versionId,
			{ runtime: "litert", quantization: "fp16" },
			new Blob(["model"]),
		),
		(err) =>
			err instanceof KourouError &&
			err.status === 400 &&
			/does not declare litert with fp16/.test(err.message),
	);
});

test("an upload canceled by build ID leaves the version without a build", async () => {
	const [modelId, versionId] = await newVersion();
	const buildId = await startUpload(modelId, versionId, Buffer.from("model"));
	await c.cancelUpload(modelId, versionId, buildId);
	assert.deepEqual((await c.version(modelId, versionId)).builds, []);
});

test("an upload resumed by build ID stores the build once", async () => {
	const [modelId, versionId] = await newVersion();
	const bytes = randomBytes(1024);
	const buildId = await startUpload(modelId, versionId, bytes);
	const state = await c.uploadState(modelId, versionId, buildId);
	assert.deepEqual(
		[state.id, state.state, state.size, state.received],
		[buildId, "uploading", bytes.length, 0],
	);
	const b = await c.resumeUpload(
		modelId,
		versionId,
		buildId,
		new Blob([bytes]),
	);
	assert.deepEqual((await c.version(modelId, versionId)).builds, [b]);
});

async function putWhole(link, bytes) {
	return fetch(link, {
		method: "PUT",
		body: bytes,
		headers: {
			"content-range": `bytes 0-${bytes.length - 1}/${bytes.length}`,
		},
	});
}

test("an upload started for a browser stores the build from its link alone", async () => {
	const [modelId, versionId] = await newVersion();
	const bytes = randomBytes(1024);
	const started = await c.startUpload(modelId, versionId, {
		...onnxInt8,
		sha256: sha256(bytes),
		size: bytes.length,
	});
	assert.ok(started.url.startsWith(`${url}/`), started.url);
	const res = await putWhole(started.url, bytes);
	assert.equal(res.status, 201, await res.clone().text());
	assert.deepEqual((await c.version(modelId, versionId)).builds, [
		await res.json(),
	]);
});

test("a fresh link for a started upload reports its progress and accepts a chunk", async () => {
	const [modelId, versionId] = await newVersion();
	const bytes = randomBytes(1024);
	const started = await c.startUpload(modelId, versionId, {
		...onnxInt8,
		sha256: sha256(bytes),
		size: bytes.length,
	});
	const link = await c.uploadLink(modelId, versionId, started.id);
	assert.deepEqual(
		[link.id, link.state, link.received, link.url.startsWith(`${url}/`)],
		[started.id, "uploading", 0, true],
	);
	assert.equal((await putWhole(link.url, bytes)).status, 201);
});

test("protecting then unprotecting a version returns it with its new protection", async () => {
	const [modelId, versionId] = await newVersion();
	assert.equal(
		(await c.protectVersion(modelId, versionId, true)).protected,
		true,
	);
	assert.equal(
		(await c.protectVersion(modelId, versionId, false)).protected,
		false,
	);
});

test("listing models returns every created model once", async () => {
	const created = (
		await Promise.all(
			[1, 2, 3].map(() => c.createModel(randomUUID(), onnxDeclared)),
		)
	).map((m) => m.id);
	const ids = new Set(created);
	const listed = (await c.models())
		.map((m) => m.id)
		.filter((id) => ids.has(id));
	assert.deepEqual(listed.sort(), created.sort());
});

test("a withdrawn key fails with 401", async () => {
	await assert.rejects(new Client({ url, key: revokedKey }).formats(), {
		name: "KourouError",
		status: 401,
	});
});
