import { createHash } from "node:crypto";
import { type Api, delays, KourouError, send, wait } from "./rest.ts";
import type { Build, Link, UploadStatus, VersionDetail } from "./types.ts";

const linkMargin = 5 * 60_000;
const maxStalls = 3;

const minChunkSize = 5 << 20;
const maxNonFinalChunks = 9_999;
const chunkUnit = 64 << 10;

export class UploadError extends Error {
	readonly buildId: string;

	constructor(buildId: string, cause: unknown) {
		super(
			`upload build ${buildId}: ${cause instanceof Error ? cause.message : cause}`,
			{ cause },
		);
		this.name = "UploadError";
		this.buildId = buildId;
	}
}

export type Upload = {
	api: Api;
	base: string;
	chunkSize: number;
	modelId: string;
	versionId: string;
	buildId: string;
	file: Blob;
};

export type State = {
	state?: string;
	received: number;
	url: string;
	expiresAt: number;
};

export function versionPath(
	modelId: string,
	versionId: string,
	...more: string[]
): string[] {
	return ["models", modelId, "versions", versionId, ...more];
}

export function uploadPath(
	modelId: string,
	versionId: string,
	buildId: string,
): string[] {
	return versionPath(modelId, versionId, "builds", buildId, "upload");
}

export function apiLink<T extends Link>(base: string, link: T): T {
	if (!link.url.startsWith("/"))
		throw new Error(`upload link "${link.url}" is not a path on the API`);
	return { ...link, url: base + link.url };
}

export function linkState(s: UploadStatus & Link): State {
	return {
		state: s.state,
		received: s.received ?? 0,
		url: s.url,
		expiresAt: Date.parse(s.expires_at) || 0,
	};
}

export async function sha256(file: Blob): Promise<string> {
	const hash = createHash("sha256");
	for await (const chunk of file.stream()) hash.update(chunk);
	return hash.digest("hex");
}

export async function upload(
	u: Upload,
	s: State,
	signal?: AbortSignal,
): Promise<Build> {
	for (let stalls = 0; ; ) {
		const from = s.received;
		try {
			if (s.expiresAt - Date.now() < linkMargin) s = await fresh(u, signal);
			if (s.state === "stored") return await storedBuild(u, signal);
			const sent = await put(u, s, signal);
			if (typeof sent !== "number") return sent;
			s = { ...s, received: sent };
			stalls = 0;
			continue;
		} catch (err) {
			if (s.received > from) stalls = 0;
			try {
				const busy = busyFor(err);
				if (busy > 0) await wait(busy, signal, err);
				else if (++stalls < maxStalls && !signal?.aborted && resumable(err))
					await pause(err, stalls, signal);
				else throw err;
			} catch (stop) {
				throw new UploadError(u.buildId, stop);
			}
		}
		s = { ...s, expiresAt: 0 };
	}
}

export async function uploadLink(
	api: Api,
	base: string,
	modelId: string,
	versionId: string,
	buildId: string,
	signal?: AbortSignal,
): Promise<UploadStatus & Link> {
	return apiLink(
		base,
		await api.do<UploadStatus & Link>(
			"GET",
			uploadPath(modelId, versionId, buildId),
			{ signal },
		),
	);
}

async function fresh(u: Upload, signal?: AbortSignal): Promise<State> {
	return linkState(
		await uploadLink(u.api, u.base, u.modelId, u.versionId, u.buildId, signal),
	);
}

async function put(
	u: Upload,
	s: State,
	signal?: AbortSignal,
): Promise<Build | number> {
	const size = u.file.size;
	const end = Math.min(
		s.received + Math.max(u.chunkSize, chunkFloor(size)),
		size,
	);
	const res = await send(s.url, {
		method: "PUT",
		body: u.file.slice(s.received, end),
		headers: { "content-range": `bytes ${s.received}-${end - 1}/${size}` },
		signal,
	});
	if (res.status === 201) return (await res.json()) as Build;
	await res.body?.cancel();
	return receivedRange(res, s.received, end);
}

function chunkFloor(size: number): number {
	const floor = Math.max(minChunkSize, Math.ceil(size / maxNonFinalChunks));
	return Math.ceil(floor / chunkUnit) * chunkUnit;
}

async function storedBuild(u: Upload, signal?: AbortSignal): Promise<Build> {
	const v = await u.api.do<VersionDetail>(
		"GET",
		versionPath(u.modelId, u.versionId),
		{ signal },
	);
	const b = v.builds.find((b) => b.id === u.buildId);
	if (!b)
		throw new Error(
			`build ${u.buildId} is stored but missing from its version`,
		);
	return b;
}

function receivedRange(res: Response, from: number, to: number): number {
	const range = res.headers.get("range") ?? "";
	const last = Number(/^bytes=0-(\d+)/.exec(range)?.[1] ?? Number.NaN);
	if (res.status !== 204 || !(last >= from && last < to)) {
		throw new Error(
			`chunk answered ${res.status} with Range "${range}", want 204 with bytes=0-N, N from ${from} to ${to - 1}`,
		);
	}
	return last + 1;
}

function resumable(err: unknown): boolean {
	if (err instanceof KourouError)
		return err.status >= 500 || err.status === 409 || err.status === 403;
	return (
		(err instanceof TypeError && err.cause !== undefined) ||
		(err instanceof DOMException && err.name === "TimeoutError")
	);
}

function busyFor(err: unknown): number {
	return err instanceof KourouError && err.status === 409 ? err.retryAfter : 0;
}

function pause(
	err: unknown,
	stalls: number,
	signal?: AbortSignal,
): Promise<void> {
	const delay = delays.retry * 2 ** (stalls - 1);
	return wait(
		Math.max(delay, err instanceof KourouError ? err.retryAfter : 0),
		signal,
		err,
	);
}
