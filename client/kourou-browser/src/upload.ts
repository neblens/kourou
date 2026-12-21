import { sha256 as sha256Hash } from "@noble/hashes/sha2.js";
import { bytesToHex } from "@noble/hashes/utils.js";

const drainLimit = 4 << 10;
const rateLimitRetries = 3;
const maxWait = 60;
export const delays = { rateLimit: 1, retry: 1 };
const loopbackHosts = ["localhost", "127.0.0.1", "[::1]"];

const linkMargin = 5 * 60_000;
const maxStalls = 3;
const minChunkSize = 5 << 20;
const maxNonFinalChunks = 9_999;
const chunkUnit = 64 << 10;

const mib = 1 << 20;
const defaultChunkSize = 64 * mib;
const chunkSizes = [32 * mib, defaultChunkSize, 128 * mib, 256 * mib];

export type UploadLink = {
	url: string;
	expires_at: string;
	state?: string;
	received?: number;
};

type State = {
	url: string;
	expiresAt: number;
	state?: string;
	received: number;
};

export class KourouError extends Error {
	readonly status: number;
	readonly retryAfter: number;

	constructor(status: number, message: string, retryAfter: number) {
		super(message);
		this.name = "KourouError";
		this.status = status;
		this.retryAfter = retryAfter;
	}
}

export class UploadError extends Error {
	constructor(cause: unknown) {
		super(`upload: ${cause instanceof Error ? cause.message : cause}`, {
			cause,
		});
		this.name = "UploadError";
	}
}

export async function sha256(
	file: Blob,
	{ signal }: { signal?: AbortSignal } = {},
): Promise<string> {
	const hash = sha256Hash.create();
	const reader = file.stream().getReader();
	try {
		for (;;) {
			signal?.throwIfAborted();
			const { done, value } = await reader.read();
			if (done) return bytesToHex(hash.digest());
			hash.update(value);
		}
	} catch (err) {
		await reader.cancel();
		throw err;
	}
}

export async function upload(
	file: Blob,
	link: UploadLink,
	refresh: (signal?: AbortSignal) => Promise<UploadLink>,
	{
		chunkSize = defaultChunkSize,
		signal,
		onProgress,
		cancel,
	}: {
		chunkSize?: number;
		signal?: AbortSignal;
		onProgress?: (received: number) => void;
		cancel?: () => Promise<void>;
	} = {},
): Promise<void> {
	if (!chunkSizes.includes(chunkSize)) {
		throw new Error(
			`chunk size must be one of ${chunkSizes.map((size) => `${size / mib} MiB`).join(", ")}`,
		);
	}
	try {
		let s = linkState(link, 0);
		for (let stalls = 0; ; ) {
			const from = s.received;
			let sent: number | undefined;
			try {
				if (s.expiresAt - Date.now() < linkMargin)
					s = linkState(await refresh(signal), s.received);
				if (s.state !== "stored") sent = await put(file, s, chunkSize, signal);
			} catch (err) {
				if (s.received > from) stalls = 0;
				try {
					const busy = busyFor(err);
					if (busy > 0) await wait(busy, signal, err);
					else if (++stalls < maxStalls && !signal?.aborted && resumable(err))
						await pause(err, stalls, signal);
					else throw err;
				} catch (stop) {
					throw new UploadError(stop);
				}
				s = { ...s, expiresAt: 0 };
				continue;
			}
			onProgress?.(sent ?? file.size);
			if (sent === undefined) return;
			s = { ...s, received: sent };
			stalls = 0;
		}
	} catch (err) {
		if (!signal?.aborted) throw err;
		await cancel?.();
		throw signal.reason;
	}
}

function linkState(link: UploadLink, received: number): State {
	return {
		url: link.url,
		expiresAt: Date.parse(link.expires_at) || 0,
		state: link.state,
		received: link.received ?? received,
	};
}

async function put(
	file: Blob,
	s: State,
	chunkSize: number,
	signal?: AbortSignal,
): Promise<number | undefined> {
	checkLink(s.url);
	const size = file.size;
	const end = Math.min(
		s.received + Math.max(chunkSize, chunkFloor(size)),
		size,
	);
	const res = await send(s.url, {
		method: "PUT",
		body: file.slice(s.received, end),
		headers: { "content-range": `bytes ${s.received}-${end - 1}/${size}` },
		signal,
	});
	await res.body?.cancel();
	if (res.status === 201) return undefined;
	return receivedRange(res, s.received, end);
}

function checkLink(raw: string): void {
	let u: URL | undefined;
	try {
		u = new URL(raw);
	} catch {}
	if (
		u?.protocol !== "https:" &&
		!(u?.protocol === "http:" && loopbackHosts.includes(u.hostname))
	) {
		throw new Error(
			`upload link "${raw}" is not https://, or http:// to localhost`,
		);
	}
}

function chunkFloor(size: number): number {
	const floor = Math.max(minChunkSize, Math.ceil(size / maxNonFinalChunks));
	return Math.ceil(floor / chunkUnit) * chunkUnit;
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
	return err instanceof TypeError;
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

async function head(res: Response): Promise<string> {
	const bytes = new Uint8Array(drainLimit);
	let size = 0;
	const reader = res.body?.getReader();
	while (reader && size < drainLimit) {
		const { done, value } = await reader.read();
		if (done) break;
		const n = Math.min(value.length, drainLimit - size);
		bytes.set(value.subarray(0, n), size);
		size += n;
	}
	await reader?.cancel();
	return new TextDecoder().decode(bytes.subarray(0, size));
}

async function answerError(res: Response): Promise<KourouError> {
	let body: { error?: unknown } = {};
	try {
		body = JSON.parse(await head(res)) ?? {};
	} catch {}
	return new KourouError(
		res.status,
		(typeof body.error === "string" && body.error) ||
			res.statusText ||
			`status ${res.status}`,
		retryAfter(res.headers.get("retry-after")),
	);
}

function retryAfter(value: string | null): number {
	if (value === null) return 0;
	if (/^[+-]?\d+$/.test(value)) return Math.max(Number(value), 0);
	const at = Date.parse(value);
	return Number.isNaN(at) ? 0 : Math.max((at - Date.now()) / 1000, 0);
}

function wait(
	seconds: number,
	signal: AbortSignal | null | undefined,
	cause: unknown,
): Promise<void> {
	if (seconds > maxWait) return Promise.reject(cause);
	return new Promise((resolve, reject) => {
		signal?.throwIfAborted();
		const stop = () => {
			clearTimeout(timer);
			reject(signal?.reason);
		};
		const timer = setTimeout(() => {
			signal?.removeEventListener("abort", stop);
			resolve();
		}, seconds * 1000);
		signal?.addEventListener("abort", stop, { once: true });
	});
}

async function send(url: string, init: RequestInit): Promise<Response> {
	for (let retries = 0; ; retries++) {
		const res = await fetch(url, { ...init, redirect: "manual" });
		if (res.status >= 200 && res.status <= 299) return res;
		const refused = await answerError(res);
		if (refused.status !== 429 || retries === rateLimitRetries) {
			throw refused;
		}
		await wait(refused.retryAfter || delays.rateLimit, init.signal, refused);
	}
}
