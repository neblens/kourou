package model

import (
	"context"
	"errors"
	"io"
	"time"
)

const FileArchive = "archive"

var (
	ErrNotFound         = errors.New("not found")
	ErrAlreadyStored    = errors.New("file already stored")
	ErrChecksumMismatch = errors.New("checksum mismatch, upload refused as damaged")
	ErrInvalidUpload    = errors.New("invalid upload")
	ErrTooLarge         = errors.New("file too large")
	ErrCancelled        = errors.New("upload cancelled")
	ErrWrongOffset      = errors.New("wrong offset")
	ErrUploadGone       = errors.New("storage upload gone")
)

type Model struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	CreatedAt time.Time         `json:"created_at"`
	Tags      map[string]string `json:"tags"`
}

type Check struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

type Version struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	SHA256    string    `json:"sha256"`
	CreatedAt time.Time `json:"created_at"`
	Check     `json:"check"`
	Object    string `json:"-"`
}

type PendingVersion struct {
	OrganisationID string
	Version
	Cancelled bool
}

type File struct {
	Body   io.ReadCloser
	Size   int64
	SHA256 string
}

type Repository interface {
	CreateModel(ctx context.Context, organisationID, name string) (Model, error)
	ListModels(ctx context.Context, organisationID string, tag Tag) ([]Model, error)
	SetTag(ctx context.Context, organisationID, modelID string, t Tag, limit int) error
	RemoveTag(ctx context.Context, organisationID, modelID, key string) error
	KeyStorage(ctx context.Context, organisationID, key string) (KeyStorage, error)
	TaggedModels(ctx context.Context, organisationID string, t Tag) ([]ModelUsage, error)
	ListVersions(ctx context.Context, organisationID, modelID string) ([]Version, error)
	Version(ctx context.Context, organisationID, modelID, versionID string) (Version, error)
	CreateVersion(ctx context.Context, organisationID, modelID string, v Version, uploadExpiresAt time.Time, u Upload) error
	PendingVersion(ctx context.Context, modelID, versionID string) (PendingVersion, error)
	Upload(ctx context.Context, versionID string) (Upload, error)
	SaveProgress(ctx context.Context, versionID string, from int64, u Upload) error
	StoreFile(ctx context.Context, versionID string, size int64, object string) (Version, error)
	UploadStatus(ctx context.Context, organisationID, modelID, versionID string) (UploadStatus, error)
	CancelVersion(ctx context.Context, versionID string) error
	CancelExpired(ctx context.Context, now time.Time) error
	DeleteVersion(ctx context.Context, organisationID, versionID string) error
	DeleteModel(ctx context.Context, organisationID, modelID string) error
	VersionToCheck(ctx context.Context, organisationID, versionID string) (Version, error)
	RecordCheck(ctx context.Context, versionID string, c Check) error
	CreateProfile(ctx context.Context, organisationID, modelID string, p Profile) (Profile, error)
	ListProfiles(ctx context.Context, organisationID, modelID string) ([]Profile, error)
	DeleteProfile(ctx context.Context, organisationID, modelID, profileID string) error
	ListBuilds(ctx context.Context, organisationID, modelID, versionID string) ([]Build, error)
	BuildToExport(ctx context.Context, organisationID, buildID string) (Build, Version, error)
	RecordBuild(ctx context.Context, organisationID, buildID string, b Build) error
}

type Storage interface {
	CreateUpload(ctx context.Context, key string) (string, error)
	PutPart(ctx context.Context, key, uploadID string, part int, r io.Reader, size int64) (string, error)
	CompleteUpload(ctx context.Context, key, uploadID string, etags []string) error
	AbortUpload(ctx context.Context, key, uploadID string) error
	Put(ctx context.Context, key string, r io.Reader, size int64) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, keys ...string) error
}

func (v Version) stored() bool {
	return v.Object != ""
}

func ListVersions(ctx context.Context, repo Repository, organisationID, modelID string) ([]Version, error) {
	if !validID(modelID) {
		return nil, ErrNotFound
	}
	return repo.ListVersions(ctx, organisationID, modelID)
}

func Open(ctx context.Context, repo Repository, storage Storage, organisationID, modelID, versionID string) (File, error) {
	if !validID(modelID) || !validID(versionID) {
		return File{}, ErrNotFound
	}
	v, err := repo.Version(ctx, organisationID, modelID, versionID)
	if err != nil {
		return File{}, err
	}
	body, err := storage.Get(ctx, objectKey(organisationID, v.ID, FileArchive, v.Object))
	if err != nil {
		return File{}, err
	}
	return File{Body: body, Size: v.Size, SHA256: v.SHA256}, nil
}

func Delete(ctx context.Context, repo Repository, organisationID, modelID, versionID string) error {
	if !validID(modelID) || !validID(versionID) {
		return ErrNotFound
	}
	v, err := repo.Version(ctx, organisationID, modelID, versionID)
	if err != nil {
		return err
	}
	return repo.DeleteVersion(ctx, organisationID, v.ID)
}

func objectKey(organisationID, versionID, file, object string) string {
	return "orgs/" + organisationID + "/versions/" + versionID + "/" + file + "/" + object
}
