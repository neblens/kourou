package model

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"
	"uuid"
)

var (
	ErrNotFound         = errors.New("not found")
	ErrAlreadyStored    = errors.New("file already stored")
	ErrChecksumMismatch = errors.New("checksum mismatch, upload refused as damaged")
	ErrInvalidUpload    = errors.New("invalid upload")
	ErrTooLarge         = errors.New("file too large")
	ErrCanceled         = errors.New("upload canceled")
	ErrWrongOffset      = errors.New("wrong offset")
	ErrChunkInProgress  = errors.New("another chunk of this build is in progress")
	ErrUploadGone       = errors.New("storage upload gone")
	ErrBucketGone       = errors.New("storage bucket gone")
	ErrNoAnswer         = errors.New("storage did not answer")
	ErrLocationGone     = errors.New("no storage location has this name")
	ErrLocationChanged  = errors.New("the organization's storage location changed during this request: retry it")
	ErrBuildExists      = errors.New("a build with this runtime and quantization already exists")
	ErrModelNameTaken   = errors.New("a model with this name already exists, ignoring case, spaces, '_' and '-' at either end, and counting each run of them inside as one separator")
	ErrVersionNameTaken = errors.New("a version with this name, ignoring case, already exists in this model")
	ErrInvalidLifetime  = errors.New("invalid lifetime")
	ErrStorageLimit     = errors.New("not enough storage")
	ErrDownloadLimit    = errors.New("monthly download limit reached")
	ErrNotWritten       = errors.New("not written")
	ErrInvalidPage      = errors.New("invalid page: after must be an ID and limit at least 1")
	ErrVersionProtected = errors.New("the version is protected: it, its builds and its model cannot be deleted")
)

type Model struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	CreatedAt   time.Time         `json:"created_at"`
	Tags        map[string]string `json:"tags"`
	Builds      []DeclaredBuild   `json:"builds"`
	UsedStorage int64             `json:"used_storage"`
}

type ModelDetail struct {
	Model
	TagStorage []TagTotal `json:"tag_storage"`
}

type Version struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	CreatedAt   time.Time `json:"created_at"`
	Protected   bool      `json:"protected"`
	UsedStorage int64     `json:"used_storage"`
}

type VersionDetail struct {
	Version
	Builds []Build `json:"builds"`
}

type File struct {
	Body   io.ReadCloser
	Size   int64
	SHA256 string
}

type Repository interface {
	CreateModel(ctx context.Context, organizationID, name, slug string, builds []DeclaredBuild, tags map[string]string, key Idempotency) (Model, error)
	IdempotentCreation(ctx context.Context, organizationID, key string) (string, FileRef, error)
	Model(ctx context.Context, organizationID, modelID string) (ModelDetail, error)
	DeclaredBuilds(ctx context.Context, organizationID, modelID string) ([]DeclaredBuild, error)
	UpdateDeclaredBuilds(ctx context.Context, organizationID, modelID string, change func([]DeclaredBuild) ([]DeclaredBuild, error)) (Model, error)
	ListModels(ctx context.Context, organizationID string, tag Tag, after string, limit int) ([]Model, error)
	SetTag(ctx context.Context, organizationID, modelID string, t Tag, limits TagLimits, maxTags, maxLimits int) error
	RemoveTag(ctx context.Context, organizationID, modelID, key string) error
	KeyStorage(ctx context.Context, organizationID, key string, first, last time.Time) (KeyStorage, error)
	TagStorage(ctx context.Context, organizationID string, t Tag, first, last time.Time) (TagStorage, error)
	SetTagLimits(ctx context.Context, organizationID string, t Tag, limits TagLimits, maxLimits int) error
	CheckTagLimits(ctx context.Context, organizationID, modelID string, size int64) error
	UsedStorage(ctx context.Context, organizationID string) (int64, error)
	StorageLocation(ctx context.Context, organizationID string) (StorageLocation, error)
	ListVersions(ctx context.Context, organizationID, modelID, after string, limit int) ([]Version, error)
	Version(ctx context.Context, organizationID, modelID, versionID string) (VersionDetail, error)
	CreateVersion(ctx context.Context, organizationID, modelID string, v Version, key Idempotency) (Version, error)
	CreateBuild(ctx context.Context, organizationID string, f FileRef, b Build, uploadExpiresAt time.Time, u Upload, storageLimit int64, key Idempotency) error
	BuildReader
	PendingFile(ctx context.Context, f FileRef) (PendingFile, error)
	Upload(ctx context.Context, f FileRef) (Upload, error)
	ClaimChunk(ctx context.Context, f FileRef, until, now time.Time) (Upload, error)
	ReleaseChunk(ctx context.Context, f FileRef, until time.Time) error
	ExtendChunk(ctx context.Context, f FileRef, from, to time.Time) error
	SaveProgress(ctx context.Context, f FileRef, from int64, u Upload) error
	StoreBuild(ctx context.Context, f FileRef, size int64, object string) (Build, error)
	UploadStatus(ctx context.Context, organizationID string, f FileRef) (UploadStatus, error)
	CancelUpload(ctx context.Context, f FileRef) error
	CancelExpired(ctx context.Context, now time.Time) error
	SetVersionProtection(ctx context.Context, organizationID, modelID, versionID string, protected bool) (Version, error)
	DeleteVersion(ctx context.Context, organizationID, modelID, versionID string) error
	DeleteBuild(ctx context.Context, organizationID string, f FileRef) error
	DeleteModel(ctx context.Context, organizationID, modelID string) error
}

type Storage interface {
	CreateUpload(ctx context.Context, key string) (string, error)
	PutPart(ctx context.Context, key, uploadID string, part int, r io.Reader, size int64) (string, error)
	CompleteUpload(ctx context.Context, key, uploadID string, etags []string) error
	AbortUpload(ctx context.Context, key, uploadID string) error
	FileReader
	Delete(ctx context.Context, keys ...string) error
}

type Resolver[S FileReader] func(ctx context.Context, location string) (S, error)

func CreateModel(ctx context.Context, repo Repository, organizationID, name string, builds []DeclaredBuild, tags []Tag, idempotencyKey string) (Model, error) {
	name = strings.TrimSpace(name)
	slug, err := modelSlug(name)
	if err != nil {
		return Model{}, err
	}
	builds, err = parseBuilds(builds)
	if err != nil {
		return Model{}, err
	}
	tagged, err := parseTags(tags)
	if err != nil {
		return Model{}, err
	}
	id, err := newIdempotency(idempotencyKey, struct {
		Kind, Name string
		Builds     []DeclaredBuild
		Tags       map[string]string
	}{"model", name, sortedBuilds(builds), tagged})
	if err != nil {
		return Model{}, err
	}
	m, err := repo.CreateModel(ctx, organizationID, name, slug, builds, tagged, id)
	return replay(ctx, repo, organizationID, id, m, err, func(f FileRef) (Model, error) {
		existing, err := repo.Model(ctx, organizationID, f.ModelID)
		return existing.Model, err
	})
}

func GetModel(ctx context.Context, repo Repository, organizationID, modelID string) (ModelDetail, error) {
	if !ValidID(modelID) {
		return ModelDetail{}, ErrNotFound
	}
	return repo.Model(ctx, organizationID, modelID)
}

func ListVersions(ctx context.Context, repo Repository, organizationID, modelID, after string, limit int) ([]Version, error) {
	if !ValidID(modelID) {
		return nil, ErrNotFound
	}
	if err := validPage(after, limit); err != nil {
		return nil, err
	}
	return repo.ListVersions(ctx, organizationID, modelID, after, limit)
}

func CreateVersion(ctx context.Context, repo Repository, organizationID, modelID, name, idempotencyKey string) (Version, error) {
	if !ValidID(modelID) {
		return Version{}, ErrNotFound
	}
	name = strings.TrimSpace(name)
	if err := validVersionName(name); err != nil {
		return Version{}, err
	}
	id, err := newIdempotency(idempotencyKey, struct{ Kind, ModelID, Name string }{"version", modelID, name})
	if err != nil {
		return Version{}, err
	}
	v, err := repo.CreateVersion(ctx, organizationID, modelID, Version{ID: uuid.NewV7().String(), Name: name}, id)
	return replay(ctx, repo, organizationID, id, v, err, func(f FileRef) (Version, error) {
		existing, err := repo.Version(ctx, organizationID, f.ModelID, f.VersionID)
		return existing.Version, err
	})
}

func GetVersion(ctx context.Context, repo Repository, organizationID string, f FileRef) (VersionDetail, error) {
	if !f.validVersion() {
		return VersionDetail{}, ErrNotFound
	}
	return repo.Version(ctx, organizationID, f.ModelID, f.VersionID)
}

func ProtectVersion(ctx context.Context, repo Repository, organizationID string, f FileRef, protected bool) (Version, error) {
	if !f.validVersion() {
		return Version{}, ErrNotFound
	}
	return repo.SetVersionProtection(ctx, organizationID, f.ModelID, f.VersionID, protected)
}

func DeleteVersion(ctx context.Context, repo Repository, organizationID string, f FileRef) error {
	if !f.validVersion() {
		return ErrNotFound
	}
	return repo.DeleteVersion(ctx, organizationID, f.ModelID, f.VersionID)
}
