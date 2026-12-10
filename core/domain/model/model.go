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
	ErrCancelled        = errors.New("upload cancelled")
	ErrWrongOffset      = errors.New("wrong offset")
	ErrUploadGone       = errors.New("storage upload gone")
	ErrBuildExists      = errors.New("a build with this runtime and quantization already exists")
	ErrModelNameTaken   = errors.New("a model with this name, ignoring case, spaces, '_' and '-', already exists")
	ErrVersionNameTaken = errors.New("a version with this name, ignoring case, already exists in this model")
	ErrInvalidLifetime  = errors.New("invalid lifetime")
	ErrStorageLimit     = errors.New("not enough storage")
	ErrDownloadLimit    = errors.New("monthly download limit reached")
	ErrNotWritten       = errors.New("not written")
)

type Model struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	CreatedAt time.Time         `json:"created_at"`
	Tags      map[string]string `json:"tags"`
	Builds    []DeclaredBuild   `json:"builds"`
}

type Version struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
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
	CreateModel(ctx context.Context, organisationID, name, slug string, builds []DeclaredBuild) (Model, error)
	Model(ctx context.Context, organisationID, modelID string) (Model, error)
	DeclaredBuilds(ctx context.Context, organisationID, modelID string) ([]DeclaredBuild, error)
	ListModels(ctx context.Context, organisationID string, tag Tag) ([]Model, error)
	SetTag(ctx context.Context, organisationID, modelID string, t Tag, limit int) error
	RemoveTag(ctx context.Context, organisationID, modelID, key string) error
	KeyStorage(ctx context.Context, organisationID, key string) (KeyStorage, error)
	TagStorage(ctx context.Context, organisationID string, t Tag) ([]ModelUsage, int64, error)
	SetTagLimit(ctx context.Context, organisationID string, t Tag, limit int64, maxLimits int) error
	CheckTagLimits(ctx context.Context, organisationID, modelID string, size int64) error
	UsedStorage(ctx context.Context, organisationID string) (int64, error)
	ListVersions(ctx context.Context, organisationID, modelID string) ([]Version, error)
	Version(ctx context.Context, organisationID, modelID, versionID string) (VersionDetail, error)
	CreateVersion(ctx context.Context, organisationID, modelID string, v Version) (Version, error)
	CreateBuild(ctx context.Context, organisationID string, f FileRef, b Build, uploadExpiresAt time.Time, u Upload, storageLimit int64) error
	Build(ctx context.Context, organisationID string, f FileRef) (Build, error)
	PendingFile(ctx context.Context, f FileRef) (PendingFile, error)
	Upload(ctx context.Context, f FileRef) (Upload, error)
	SaveProgress(ctx context.Context, f FileRef, from int64, u Upload) error
	StoreBuild(ctx context.Context, f FileRef, size int64, object string) (Build, error)
	UploadStatus(ctx context.Context, organisationID string, f FileRef) (UploadStatus, error)
	CancelUpload(ctx context.Context, f FileRef) error
	CancelExpired(ctx context.Context, now time.Time) error
	DeleteVersion(ctx context.Context, organisationID, modelID, versionID string) error
	DeleteBuild(ctx context.Context, organisationID string, f FileRef) error
	DeleteModel(ctx context.Context, organisationID, modelID string) error
	DownloadUsage(ctx context.Context, organisationID string, month time.Time) (limit, downloaded int64, err error)
	AddDownloadedBytes(ctx context.Context, downloaded map[MonthlyDownload]int64) error
}

type Storage interface {
	CreateUpload(ctx context.Context, key string) (string, error)
	PutPart(ctx context.Context, key, uploadID string, part int, r io.Reader, size int64) (string, error)
	CompleteUpload(ctx context.Context, key, uploadID string, etags []string) error
	AbortUpload(ctx context.Context, key, uploadID string) error
	Get(ctx context.Context, key string, offset int64) (io.ReadCloser, error)
	Delete(ctx context.Context, keys ...string) error
}

func CreateModel(ctx context.Context, repo Repository, organisationID, name string, builds []DeclaredBuild) (Model, error) {
	name = strings.TrimSpace(name)
	slug, err := modelSlug(name)
	if err != nil {
		return Model{}, err
	}
	if err := validateBuilds(builds); err != nil {
		return Model{}, err
	}
	return repo.CreateModel(ctx, organisationID, name, slug, builds)
}

func GetModel(ctx context.Context, repo Repository, organisationID, modelID string) (Model, error) {
	if !validID(modelID) {
		return Model{}, ErrNotFound
	}
	return repo.Model(ctx, organisationID, modelID)
}

func ListVersions(ctx context.Context, repo Repository, organisationID, modelID string) ([]Version, error) {
	if !validID(modelID) {
		return nil, ErrNotFound
	}
	return repo.ListVersions(ctx, organisationID, modelID)
}

func CreateVersion(ctx context.Context, repo Repository, organisationID, modelID, name string) (Version, error) {
	if !validID(modelID) {
		return Version{}, ErrNotFound
	}
	name = strings.TrimSpace(name)
	if err := validVersionName(name); err != nil {
		return Version{}, err
	}
	return repo.CreateVersion(ctx, organisationID, modelID, Version{ID: uuid.NewV7().String(), Name: name})
}

func GetVersion(ctx context.Context, repo Repository, organisationID string, f FileRef) (VersionDetail, error) {
	if !f.validVersion() {
		return VersionDetail{}, ErrNotFound
	}
	return repo.Version(ctx, organisationID, f.ModelID, f.VersionID)
}

func DeleteVersion(ctx context.Context, repo Repository, organisationID string, f FileRef) error {
	if !f.validVersion() {
		return ErrNotFound
	}
	return repo.DeleteVersion(ctx, organisationID, f.ModelID, f.VersionID)
}
