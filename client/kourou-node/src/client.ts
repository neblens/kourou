import { checkedFile, deviceURL } from "./download.ts";
import { Api, baseURL, delays, KourouError, send } from "./rest.ts";
import type {
	Build,
	CreateOptions,
	DeclaredBuild,
	File,
	Formats,
	KeyStorage,
	Link,
	Model,
	ModelDetail,
	MonthRange,
	NewBuild,
	NotificationSettings,
	Options,
	OrganizationStorage,
	Replayed,
	StartedUpload,
	Subscription,
	Tag,
	TagLimits,
	TagStorage,
	UploadStatus,
	Version,
	VersionDetail,
} from "./types.ts";
import {
	apiLink,
	linkState,
	sha256,
	type Upload,
	UploadError,
	upload,
	uploadLink,
	uploadPath,
	versionPath,
} from "./upload.ts";

const apiVersion = "/v1";
const mib = 1 << 20;
export const defaultChunkSize = 64 * mib;
const chunkSizes = [32 * mib, defaultChunkSize, 128 * mib, 256 * mib];

const validKey = /^kou_[0-9a-f]{64}$/;

function months(from?: string, to?: string): URLSearchParams {
	const query = new URLSearchParams();
	if (from) query.set("from", from);
	if (to) query.set("to", to);
	return query;
}
const maxTimeout = (2 ** 31 - 1) / 1000;

export type Config = {
	url: string;
	key: string;
	chunkSize?: number;
	timeout?: number;
};

export class Client {
	readonly #api: Api;
	readonly #base: string;
	readonly #chunkSize: number;

	constructor({
		url,
		key,
		chunkSize = defaultChunkSize,
		timeout = delays.timeout,
	}: Config) {
		this.#base = baseURL(url);
		if (!validKey.test(key))
			throw new Error(
				"key is not kou_ followed by 64 lowercase hex characters",
			);
		if (!chunkSizes.includes(chunkSize)) {
			throw new Error(
				`chunk size must be one of ${chunkSizes.map((size) => `${size / mib} MiB`).join(", ")}`,
			);
		}
		if (!(timeout > 0 && timeout <= maxTimeout)) {
			throw new Error(
				`timeout must be above 0 and at most ${maxTimeout} seconds`,
			);
		}
		this.#api = new Api(this.#base + apiVersion, key, timeout);
		this.#chunkSize = chunkSize;
	}

	createModel(
		name: string,
		builds: DeclaredBuild[],
		{
			tags,
			idempotencyKey,
			signal,
		}: CreateOptions & { tags?: Record<string, string> } = {},
	): Promise<Model> {
		return this.#api.do("POST", ["models"], {
			body: { name, builds, tags },
			signal,
			idempotencyKey,
		});
	}

	models(tag?: Tag, { signal }: Options = {}): Promise<Model[]> {
		const query = new URLSearchParams(
			tag && { tag: `${tag.key}=${tag.value}` },
		);
		return this.#api.all(["models"], { query, signal });
	}

	model(id: string, { signal }: Options = {}): Promise<ModelDetail> {
		return this.#api.do("GET", ["models", id], { signal });
	}

	addDeclaredBuild(
		modelId: string,
		runtime: string,
		quantization: string,
		{ signal }: Options = {},
	): Promise<Model> {
		return this.#api.do(
			"PUT",
			["models", modelId, "builds", runtime, quantization],
			{ signal },
		);
	}

	deleteDeclaredBuild(
		modelId: string,
		runtime: string,
		quantization: string,
		{ signal }: Options = {},
	): Promise<Model> {
		return this.#api.do(
			"DELETE",
			["models", modelId, "builds", runtime, quantization],
			{ signal },
		);
	}

	deleteModel(id: string, { signal }: Options = {}): Promise<void> {
		return this.#api.do("DELETE", ["models", id], { signal });
	}

	setTag(
		modelId: string,
		key: string,
		value: string,
		{ storage_limit, download_limit, signal }: Options & TagLimits = {},
	): Promise<void> {
		return this.#api.do("PUT", ["models", modelId, "tags", key], {
			body: { value, storage_limit, download_limit },
			signal,
		});
	}

	removeTag(
		modelId: string,
		key: string,
		{ signal }: Options = {},
	): Promise<void> {
		return this.#api.do("DELETE", ["models", modelId, "tags", key], { signal });
	}

	keyStorage(
		key: string,
		{ from, to, signal }: MonthRange = {},
	): Promise<KeyStorage> {
		return this.#api.do("GET", ["tags", key], {
			query: months(from, to),
			signal,
		});
	}

	formats({ signal }: Options = {}): Promise<Formats> {
		return this.#api.do("GET", ["formats"], { signal });
	}

	storage({ signal }: Options = {}): Promise<OrganizationStorage> {
		return this.#api.do("GET", ["storage"], { signal });
	}

	tagStorage(
		tag: Tag,
		{ from, to, signal }: MonthRange = {},
	): Promise<TagStorage> {
		return this.#api.do("GET", ["tags", tag.key, tag.value], {
			query: months(from, to),
			signal,
		});
	}

	setTagLimits(
		tag: Tag,
		limits: TagLimits,
		{ signal }: Options = {},
	): Promise<void> {
		return this.#api.do("PATCH", ["tags", tag.key, tag.value], {
			body: limits,
			signal,
		});
	}

	createVersion(
		modelId: string,
		name: string,
		{ idempotencyKey, signal }: CreateOptions = {},
	): Promise<Version> {
		return this.#api.do("POST", ["models", modelId, "versions"], {
			body: { name },
			signal,
			idempotencyKey,
		});
	}

	versions(modelId: string, { signal }: Options = {}): Promise<Version[]> {
		return this.#api.all(["models", modelId, "versions"], { signal });
	}

	version(
		modelId: string,
		versionId: string,
		{ signal }: Options = {},
	): Promise<VersionDetail> {
		return this.#api.do("GET", versionPath(modelId, versionId), { signal });
	}

	deleteVersion(
		modelId: string,
		versionId: string,
		{ signal }: Options = {},
	): Promise<void> {
		return this.#api.do("DELETE", versionPath(modelId, versionId), { signal });
	}

	protectVersion(
		modelId: string,
		versionId: string,
		protect: boolean,
		{ signal }: Options = {},
	): Promise<Version> {
		return this.#api.do("PATCH", versionPath(modelId, versionId), {
			body: { protected: protect },
			signal,
		});
	}

	deleteBuild(
		modelId: string,
		versionId: string,
		buildId: string,
		{ signal }: Options = {},
	): Promise<void> {
		return this.#api.do(
			"DELETE",
			versionPath(modelId, versionId, "builds", buildId),
			{ signal },
		);
	}

	createSubscription(
		url: string,
		{ signal }: Options = {},
	): Promise<Subscription> {
		return this.#api.do("POST", ["subscriptions"], { body: { url }, signal });
	}

	listSubscriptions({ signal }: Options = {}): Promise<Subscription[]> {
		return this.#api.do("GET", ["subscriptions"], { signal });
	}

	deleteSubscription(id: string, { signal }: Options = {}): Promise<void> {
		return this.#api.do("DELETE", ["subscriptions", id], { signal });
	}

	notificationSettings({
		signal,
	}: Options = {}): Promise<NotificationSettings> {
		return this.#api.do("GET", ["notifications"], { signal });
	}

	setNotificationRetries(
		retries: number,
		{ signal }: Options = {},
	): Promise<NotificationSettings> {
		return this.#api.do("PATCH", ["notifications"], {
			body: { retries },
			signal,
		});
	}

	replayNotifications(
		subscriptionId: string,
		since: Date,
		{ signal }: Options = {},
	): Promise<Replayed> {
		return this.#api.do("POST", ["subscriptions", subscriptionId, "replay"], {
			body: { since: since.toISOString() },
			signal,
		});
	}

	async startUpload(
		modelId: string,
		versionId: string,
		b: NewBuild & { sha256: string; size: number },
		{ idempotencyKey, signal }: CreateOptions = {},
	): Promise<StartedUpload> {
		const body = {
			runtime: b.runtime,
			quantization: b.quantization || undefined,
			sha256: b.sha256,
			size: b.size,
			upload_lifetime: b.uploadLifetime || undefined,
		};
		let started: StartedUpload;
		try {
			started = await this.#api.do(
				"POST",
				versionPath(modelId, versionId, "builds"),
				{ body, signal, idempotencyKey },
			);
		} catch (err) {
			if (err instanceof KourouError && err.buildId)
				throw new UploadError(err.buildId, err);
			throw err;
		}
		try {
			return apiLink(this.#base, started);
		} catch (err) {
			throw new UploadError(started.id, err);
		}
	}

	async uploadLink(
		modelId: string,
		versionId: string,
		buildId: string,
		{ signal }: Options = {},
	): Promise<UploadStatus & Link> {
		return uploadLink(
			this.#api,
			this.#base,
			modelId,
			versionId,
			buildId,
			signal,
		);
	}

	async uploadBuild(
		modelId: string,
		versionId: string,
		b: NewBuild,
		file: Blob,
		{ idempotencyKey, signal }: CreateOptions = {},
	): Promise<Build> {
		const started = await this.startUpload(
			modelId,
			versionId,
			{ ...b, sha256: b.sha256 || (await sha256(file)), size: file.size },
			{ idempotencyKey, signal },
		);
		return upload(
			this.#upload(modelId, versionId, started.id, file),
			linkState(started),
			signal,
		);
	}

	resumeUpload(
		modelId: string,
		versionId: string,
		buildId: string,
		file: Blob,
		{ signal }: Options = {},
	): Promise<Build> {
		return upload(
			this.#upload(modelId, versionId, buildId, file),
			{ received: 0, url: "", expiresAt: 0 },
			signal,
		);
	}

	async uploadState(
		modelId: string,
		versionId: string,
		buildId: string,
		{ signal }: Options = {},
	): Promise<UploadStatus> {
		const { url, expires_at, ...status } = await this.#api.do<
			UploadStatus & Link
		>("GET", uploadPath(modelId, versionId, buildId), { signal });
		return status;
	}

	cancelUpload(
		modelId: string,
		versionId: string,
		buildId: string,
		{ signal }: Options = {},
	): Promise<void> {
		return this.#api.do("DELETE", uploadPath(modelId, versionId, buildId), {
			signal,
		});
	}

	download(
		modelId: string,
		versionId: string,
		buildId: string,
		{ signal }: Options = {},
	): Promise<File> {
		return this.#api.within(signal, async (signal) => {
			const link = await this.downloadLink(modelId, versionId, buildId, {
				signal,
			});
			return checkedFile(
				await send(link.url, {
					headers: { "accept-encoding": "identity" },
					signal,
				}),
			);
		});
	}

	async downloadLink(
		modelId: string,
		versionId: string,
		buildId: string,
		{ lifetime, signal }: Options & { lifetime?: number } = {},
	): Promise<Link> {
		const path = versionPath(modelId, versionId, "builds", buildId, "links");
		const link = await this.#api.do<Link>("POST", path, {
			body: { lifetime: lifetime || undefined },
			signal,
		});
		deviceURL(link.url);
		return link;
	}

	#upload(
		modelId: string,
		versionId: string,
		buildId: string,
		file: Blob,
	): Upload {
		return {
			api: this.#api,
			base: this.#base,
			chunkSize: this.#chunkSize,
			modelId,
			versionId,
			buildId,
			file,
		};
	}
}
