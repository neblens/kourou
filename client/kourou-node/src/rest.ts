const drainLimit = 4 << 10;
const rateLimitRetries = 3;
const maxWait = 60;
const pageSize = 1000;
export const delays = { rateLimit: 1, retry: 1, timeout: 30 };
const loopbackHosts = ["localhost", "127.0.0.1", "[::1]"];

export class KourouError extends Error {
	readonly status: number;
	readonly retryAfter: number;
	readonly buildId: string;

	constructor(
		status: number,
		message: string,
		retryAfter: number,
		buildId: string,
	) {
		super(message);
		this.name = "KourouError";
		this.status = status;
		this.retryAfter = retryAfter;
		this.buildId = buildId;
	}
}

async function head(res: Response): Promise<string> {
	const bytes = new Uint8Array(drainLimit);
	let size = 0;
	for await (const chunk of res.body ?? []) {
		const n = Math.min(chunk.length, drainLimit - size);
		bytes.set(chunk.subarray(0, n), size);
		size += n;
		if (size === drainLimit) break;
	}
	return new TextDecoder().decode(bytes.subarray(0, size));
}

async function answerError(res: Response): Promise<KourouError> {
	let body: { error?: unknown; build_id?: unknown } = {};
	try {
		body = JSON.parse(await head(res)) ?? {};
	} catch {}
	return new KourouError(
		res.status,
		(typeof body.error === "string" && body.error) ||
			res.statusText ||
			`status ${res.status}`,
		retryAfter(res.headers.get("retry-after")),
		typeof body.build_id === "string" ? body.build_id : "",
	);
}

function retryAfter(value: string | null): number {
	if (value === null) return 0;
	if (/^[+-]?\d+$/.test(value)) return Math.max(Number(value), 0);
	const at = Date.parse(value);
	return Number.isNaN(at) ? 0 : Math.max((at - Date.now()) / 1000, 0);
}

export function baseURL(raw: string): string {
	const u = URL.parse(raw);
	const secure =
		u &&
		(u.protocol === "https:" ||
			(u.protocol === "http:" && loopbackHosts.includes(u.hostname)));
	if (
		!secure ||
		!u.host ||
		u.username ||
		u.password ||
		raw.includes("?") ||
		u.hash
	) {
		throw new Error(
			`URL "${raw}" is not https://<host>[/<path>], or http:// to localhost`,
		);
	}
	return `${u.origin}${u.pathname}`.replace(/\/$/, "");
}

export function endpoint(segments: string[]): string {
	return segments
		.map((segment) => {
			if (
				typeof segment !== "string" ||
				segment === "" ||
				segment === "." ||
				segment === ".."
			) {
				throw new Error(`invalid id "${segment}"`);
			}
			return `/${encodeURIComponent(segment)}`;
		})
		.join("");
}

export function wait(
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

export async function send(url: string, init: RequestInit): Promise<Response> {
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

export class Api {
	readonly #url: string;
	readonly #key: string;
	readonly #timeout: number;

	constructor(url: string, key: string, timeout: number) {
		this.#url = url;
		this.#key = key;
		this.#timeout = timeout;
	}

	async within<T>(
		signal: AbortSignal | undefined,
		call: (signal: AbortSignal) => Promise<T>,
	): Promise<T> {
		const late = new AbortController();
		const timer = setTimeout(
			() =>
				late.abort(
					new DOMException(
						`Kourou did not answer within ${this.#timeout} s`,
						"TimeoutError",
					),
				),
			this.#timeout * 1000,
		);
		try {
			return await call(
				signal ? AbortSignal.any([signal, late.signal]) : late.signal,
			);
		} finally {
			clearTimeout(timer);
		}
	}

	do<T>(method: string, segments: string[], options: Call = {}): Promise<T> {
		return this.within(options.signal, (signal) =>
			this.#do(method, segments, { ...options, signal }),
		);
	}

	async #do<T>(
		method: string,
		segments: string[],
		{ query, body, signal, idempotencyKey }: Call,
	): Promise<T> {
		let path = endpoint(segments);
		if (query?.size) path += `?${query}`;
		const headers: Record<string, string> = {
			authorization: `Bearer ${this.#key}`,
		};
		if (body !== undefined) headers["content-type"] = "application/json";
		if (idempotencyKey) headers["idempotency-key"] = idempotencyKey;
		const res = await send(this.#url + path, {
			method,
			headers,
			body: body === undefined ? null : JSON.stringify(body),
			signal,
		});
		const text = await res.text();
		try {
			return text ? JSON.parse(text) : (undefined as T);
		} catch (err) {
			throw new Error(
				`decode ${method} ${path} answer: ${(err as Error).message}`,
			);
		}
	}

	all<T>(
		segments: string[],
		{ query, signal }: { query?: URLSearchParams; signal?: AbortSignal } = {},
	): Promise<T[]> {
		return this.within(signal, async (signal) => {
			query = new URLSearchParams(query);
			query.set("limit", String(pageSize));
			const all: T[] = [];
			for (;;) {
				const page = await this.#do<{ items: T[]; next?: string }>(
					"GET",
					segments,
					{ query, signal },
				);
				all.push(...page.items);
				if (!page.next) return all;
				if (page.items.length === 0 || page.next === query.get("after")) {
					throw new Error(
						`list ${segments.join("/")}: the server answered a page that does not move forward`,
					);
				}
				query.set("after", page.next);
			}
		});
	}
}

type Call = {
	query?: URLSearchParams;
	body?: unknown;
	signal?: AbortSignal;
	idempotencyKey?: string;
};
