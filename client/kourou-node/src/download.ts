import { createHash } from "node:crypto";
import { baseURL } from "./rest.ts";
import type { File } from "./types.ts";

export function deviceURL(link: string): void {
	const u = URL.parse(link);
	try {
		if (!u) throw new Error();
		u.search = "";
		baseURL(u.href);
	} catch {
		throw new Error(
			`download link "${link}" is not https://, or http:// to localhost`,
		);
	}
}

export function checkedFile(res: Response): File {
	const length = res.headers.get("content-length");
	const size = length === null ? -1 : Number(length);
	const sha256 = res.headers.get("kourou-sha256") ?? "";
	const hash = createHash("sha256");
	let read = 0;
	const body = (res.body as ReadableStream<Uint8Array>).pipeThrough(
		new TransformStream<Uint8Array, Uint8Array>({
			transform(chunk, controller) {
				hash.update(chunk);
				read += chunk.length;
				controller.enqueue(chunk);
			},
			flush() {
				const sum = hash.digest("hex");
				if ((size >= 0 && read !== size) || sum !== sha256) {
					throw new Error(
						`download damaged: ${read} bytes with SHA-256 ${sum}, want ${size} bytes with ${sha256}`,
					);
				}
			},
		}),
	);
	return { body, size, sha256 };
}
