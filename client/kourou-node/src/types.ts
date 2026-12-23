export type Options = { signal?: AbortSignal };

export type CreateOptions = Options & { idempotencyKey?: string };

export type DeclaredBuild = { runtime: string; quantizations: string[] };

export type Model = {
	id: string;
	name: string;
	created_at: string;
	tags: Record<string, string>;
	builds: DeclaredBuild[];
	used_storage: number;
};

export type Tag = { key: string; value: string };

export type ModelTagStorage = Omit<TagUsage, "months"> & { key: string };

export type ModelDetail = Model & { tag_storage: ModelTagStorage[] };

export type Version = {
	id: string;
	name: string;
	created_at: string;
	protected: boolean;
	used_storage: number;
};

export type Build = {
	id: string;
	runtime: string;
	quantization: string;
	size: number;
	sha256: string;
	created_at: string;
	location: string;
	encrypted: boolean;
};

export type VersionDetail = Version & { builds: Build[] };

export type UploadStatus = {
	id: string;
	state: string;
	upload_expires_at: string;
	size: number;
	received: number;
};

export type NewBuild = {
	runtime: string;
	quantization?: string;
	sha256?: string;
	uploadLifetime?: number;
};

export type Link = { url: string; expires_at: string };

export type StartedUpload = UploadStatus & Link;

export type File = {
	body: ReadableStream<Uint8Array>;
	size: number;
	sha256: string;
};

export type Formats = { uploads: Record<string, string[]> };

export type OrganizationStorage = {
	used_storage: number;
	storage_limit: number;
	remaining_storage: number;
	location: string;
	region: string;
};

export type MonthRange = Options & { from?: string; to?: string };

export type MonthUsage = {
	month: string;
	downloaded_bytes: number;
	stored_bytes: number;
};

export type TagUsage = {
	value: string;
	used_storage: number;
	storage_limit: number;
	download_limit: number;
	months: MonthUsage[];
};

export type TagLimits = { storage_limit?: number; download_limit?: number };

export type KeyStorage = { key: string; values: TagUsage[]; untagged: number };

export type ModelUsage = { id: string; name: string; used_storage: number };

export type TagStorage = {
	key: string;
	value: string;
	used_storage: number;
	storage_limit: number;
	download_limit: number;
	remaining_storage: number;
	models: ModelUsage[];
	months: MonthUsage[];
};

export type Subscription = {
	id: string;
	url: string;
	secret?: string;
	created_at: string;
};

export type NotificationSettings = { retries: number };

export type Replayed = { queued: number; resume_from?: string };
