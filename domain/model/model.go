package model

import (
	"context"
	"errors"
	"io"
	"time"
)

const (
	FileConfig  = "config"
	FileWeights = "weights"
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
)

type Model struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	CreatedAt time.Time         `json:"created_at"`
	Tags      map[string]string `json:"tags"`
}

type Version struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	ConfigSize    int64     `json:"config_size"`
	ConfigSHA256  string    `json:"config_sha256"`
	WeightsSize   int64     `json:"weights_size"`
	WeightsSHA256 string    `json:"weights_sha256"`
	CreatedAt     time.Time `json:"created_at"`
	ConfigObject  string    `json:"-"`
	WeightsObject string    `json:"-"`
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
	CreateVersion(ctx context.Context, organisationID, modelID string, v Version, uploadExpiresAt time.Time, uploads []Upload) error
	PendingVersion(ctx context.Context, modelID, versionID string) (PendingVersion, error)
	Upload(ctx context.Context, versionID, file string) (Upload, error)
	SaveProgress(ctx context.Context, versionID string, from int64, u Upload) error
	StoreFile(ctx context.Context, versionID, file string, size int64, object string) (Version, error)
	UploadStatus(ctx context.Context, organisationID, modelID, versionID string) (UploadStatus, error)
	CancelVersion(ctx context.Context, versionID string) ([]Abandoned, error)
	CancelExpired(ctx context.Context, now time.Time) ([]Abandoned, error)
	ReleaseFiles(ctx context.Context, versionID string) error
	DeleteVersion(ctx context.Context, organisationID, versionID string) error
}

type Storage interface {
	CreateUpload(ctx context.Context, key string) (string, error)
	PutPart(ctx context.Context, key, uploadID string, part int, r io.Reader, size int64) (string, error)
	CompleteUpload(ctx context.Context, key, uploadID string, etags []string) error
	AbortUpload(ctx context.Context, key, uploadID string) error
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, keys ...string) error
}

func (v Version) file(name string) (size int64, sha256, object string) {
	if name == FileConfig {
		return v.ConfigSize, v.ConfigSHA256, v.ConfigObject
	}
	return v.WeightsSize, v.WeightsSHA256, v.WeightsObject
}

func (v Version) stored() bool {
	return v.ConfigObject != "" && v.WeightsObject != ""
}

func ListVersions(ctx context.Context, repo Repository, organisationID, modelID string) ([]Version, error) {
	if !validID(modelID) {
		return nil, ErrNotFound
	}
	return repo.ListVersions(ctx, organisationID, modelID)
}

func Open(ctx context.Context, repo Repository, storage Storage, organisationID, modelID, versionID, file string) (File, error) {
	if (file != FileConfig && file != FileWeights) || !validID(modelID) || !validID(versionID) {
		return File{}, ErrNotFound
	}
	v, err := repo.Version(ctx, organisationID, modelID, versionID)
	if err != nil {
		return File{}, err
	}
	size, sum, object := v.file(file)
	body, err := storage.Get(ctx, objectKey(organisationID, v.ID, file, object))
	if err != nil {
		return File{}, err
	}
	return File{Body: body, Size: size, SHA256: sum}, nil
}

func Delete(ctx context.Context, repo Repository, storage Storage, organisationID, modelID, versionID string) error {
	if !validID(modelID) || !validID(versionID) {
		return ErrNotFound
	}
	v, err := repo.Version(ctx, organisationID, modelID, versionID)
	if err != nil {
		return err
	}
	if err := storage.Delete(ctx, objectKey(organisationID, v.ID, FileConfig, v.ConfigObject), objectKey(organisationID, v.ID, FileWeights, v.WeightsObject)); err != nil {
		return err
	}
	return repo.DeleteVersion(ctx, organisationID, v.ID)
}

func objectKey(organisationID, versionID, file, object string) string {
	return "orgs/" + organisationID + "/versions/" + versionID + "/" + file + "/" + object
}
