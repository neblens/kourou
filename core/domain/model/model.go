package model

import (
	"context"
	"errors"
	"io"
	"time"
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
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
	Object    string    `json:"-"`
}

type File struct {
	Body   io.ReadCloser
	Size   int64
	SHA256 string
}

type Repository interface {
	CreateModel(ctx context.Context, organisationID, name string, builds []DeclaredBuild) (Model, error)
	Model(ctx context.Context, organisationID, modelID string) (Model, error)
	DeclaredBuilds(ctx context.Context, organisationID, modelID string) ([]DeclaredBuild, error)
	ListModels(ctx context.Context, organisationID string, tag Tag) ([]Model, error)
	SetTag(ctx context.Context, organisationID, modelID string, t Tag, limit int) error
	RemoveTag(ctx context.Context, organisationID, modelID, key string) error
	KeyStorage(ctx context.Context, organisationID, key string) (KeyStorage, error)
	TaggedModels(ctx context.Context, organisationID string, t Tag) ([]ModelUsage, error)
	ListVersions(ctx context.Context, organisationID, modelID string) ([]Version, error)
	Version(ctx context.Context, organisationID, modelID, versionID string) (Version, error)
	CreateVersion(ctx context.Context, organisationID, modelID string, v Version, uploadExpiresAt time.Time, u Upload) error
	CreateBuild(ctx context.Context, organisationID string, f FileRef, b Build, uploadExpiresAt time.Time, u Upload) error
	ListBuilds(ctx context.Context, organisationID, modelID, versionID string) ([]Build, error)
	Build(ctx context.Context, organisationID string, f FileRef) (Build, error)
	PendingFile(ctx context.Context, f FileRef) (PendingFile, error)
	Upload(ctx context.Context, f FileRef) (Upload, error)
	SaveProgress(ctx context.Context, f FileRef, from int64, u Upload) error
	StoreFile(ctx context.Context, f FileRef, size int64, object string) (Version, error)
	StoreBuild(ctx context.Context, f FileRef, size int64, object string) (Build, error)
	UploadStatus(ctx context.Context, organisationID string, f FileRef) (UploadStatus, error)
	CancelUpload(ctx context.Context, f FileRef) error
	CancelExpired(ctx context.Context, now time.Time) error
	DeleteVersion(ctx context.Context, organisationID string, f FileRef) error
	DeleteBuild(ctx context.Context, organisationID string, f FileRef) error
	DeleteModel(ctx context.Context, organisationID, modelID string) error
}

type Storage interface {
	CreateUpload(ctx context.Context, key string) (string, error)
	PutPart(ctx context.Context, key, uploadID string, part int, r io.Reader, size int64) (string, error)
	CompleteUpload(ctx context.Context, key, uploadID string, etags []string) error
	AbortUpload(ctx context.Context, key, uploadID string) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, keys ...string) error
}

func CreateModel(ctx context.Context, repo Repository, organisationID, name string, builds []DeclaredBuild) (Model, error) {
	if err := validateBuilds(builds); err != nil {
		return Model{}, err
	}
	return repo.CreateModel(ctx, organisationID, name, builds)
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

func Open(ctx context.Context, repo Repository, storage Storage, organisationID string, f FileRef) (File, error) {
	file, object, err := storedFile(ctx, repo, organisationID, f)
	if err != nil {
		return File{}, err
	}
	if file.Body, err = storage.Get(ctx, f.objectKey(organisationID, object)); err != nil {
		return File{}, err
	}
	return file, nil
}

func Delete(ctx context.Context, repo Repository, organisationID string, f FileRef) error {
	if !f.valid() {
		return ErrNotFound
	}
	if f.Kind() == FileBuild {
		return repo.DeleteBuild(ctx, organisationID, f)
	}
	return repo.DeleteVersion(ctx, organisationID, f)
}
