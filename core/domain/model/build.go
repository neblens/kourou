package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"go.opentelemetry.io/otel/log"
)

const (
	DefaultQuantization = "fp32"
	DefaultLocation     = "default"
)

var (
	runtimes      = []string{"onnxruntime", "litert", "executorch"}
	quantizations = []string{"fp32", "fp16", "int8", "int4"}
)

type Formats struct {
	Uploads map[string][]string `json:"uploads"`
}

func SupportedFormats() Formats {
	uploads := make(map[string][]string, len(runtimes))
	for _, runtime := range runtimes {
		uploads[runtime] = slices.Clone(quantizations)
	}
	return Formats{Uploads: uploads}
}

type Build struct {
	ID           string    `json:"id"`
	Runtime      string    `json:"runtime"`
	Quantization string    `json:"quantization"`
	Size         int64     `json:"size"`
	SHA256       string    `json:"sha256"`
	CreatedAt    time.Time `json:"created_at"`
	Location     string    `json:"location"`
	Encrypted    bool      `json:"encrypted"`
	Object       string    `json:"-"`
	DataKey      string    `json:"-"`
}

type UnfinishedBuildError struct {
	BuildID string
}

func (e *UnfinishedBuildError) Error() string { return ErrBuildExists.Error() }

func (e *UnfinishedBuildError) Unwrap() error { return ErrBuildExists }

func (b Build) parse() (Build, error) {
	runtime, err := parseRuntime(ErrInvalidUpload, b.Runtime)
	if err != nil {
		return Build{}, err
	}
	b.Runtime = runtime
	return b, oneOf(ErrInvalidUpload, "quantization", b.Quantization, quantizations)
}

func StartBuildUpload(ctx context.Context, logs log.LoggerProvider, repo Repository, storageAt Resolver[Storage], keys Keys, organizationID string, f FileRef, b Build, maxSize, storageLimit, lifetimeSeconds int64, idempotencyKey string) (UploadStatus, error) {
	if !f.validVersion() {
		return UploadStatus{}, ErrNotFound
	}
	b, err := b.parseStart(lifetimeSeconds)
	if err != nil {
		return UploadStatus{}, err
	}
	id, err := newIdempotency(idempotencyKey, struct {
		Kind, ModelID, VersionID, Runtime, Quantization, SHA256 string
		Size, UploadLifetime                                    int64
	}{"build", f.ModelID, f.VersionID, b.Runtime, b.Quantization, b.SHA256, b.Size, lifetimeSeconds})
	if err != nil {
		return UploadStatus{}, err
	}
	started, found, err := previous(ctx, repo, organizationID, id)
	if err != nil {
		return UploadStatus{}, err
	}
	if found {
		return UploadState(ctx, repo, organizationID, started)
	}
	existing := func(f FileRef) (UploadStatus, error) { return UploadState(ctx, repo, organizationID, f) }
	if err := checkRoom(ctx, repo, organizationID, f, b, maxSize, storageLimit); err != nil {
		return replay(ctx, repo, organizationID, id, UploadStatus{}, err, existing)
	}
	storage, at, err := organizationStorage(ctx, repo, storageAt, organizationID)
	if err != nil {
		return UploadStatus{}, err
	}
	b.Location = at
	if keys != nil {
		if b.DataKey, err = keys.NewDataKey(ctx); err != nil {
			return UploadStatus{}, err
		}
	}
	b.ID = uuid.NewV7().String()
	f.BuildID = b.ID
	object := uuid.NewV7().String()
	key := f.objectKey(organizationID, object)
	uploadID, err := storage.CreateUpload(ctx, key)
	if err != nil {
		return UploadStatus{}, err
	}
	expiresAt := time.Now().Add(time.Duration(lifetimeSeconds) * time.Second).Truncate(time.Second).UTC()
	if err := repo.CreateBuild(ctx, organizationID, f, b, expiresAt, Upload{Size: b.Size, Object: object, StorageUploadID: uploadID}, storageLimit, id); err != nil {
		abort(ctx, logs, storage, key, uploadID)
		return replay(ctx, repo, organizationID, id, UploadStatus{}, err, existing)
	}
	return UploadStatus{ID: f.BuildID, State: StateUploading, UploadExpiresAt: expiresAt, Size: b.Size, File: f}, nil
}

func organizationStorage(ctx context.Context, repo Repository, storageAt Resolver[Storage], organizationID string) (Storage, string, error) {
	at, err := repo.StorageLocation(ctx, organizationID)
	if err != nil {
		return nil, "", err
	}
	storage, err := storageAt(ctx, at.Name)
	if errors.Is(err, ErrLocationGone) {
		return nil, "", ErrLocationChanged
	}
	return storage, at.Name, err
}

func (b Build) parseStart(lifetimeSeconds int64) (Build, error) {
	b, err := b.parse()
	if err != nil {
		return Build{}, err
	}
	if b.SHA256, err = parseSHA256(b.SHA256); err != nil {
		return Build{}, err
	}
	if b.Size < 1 {
		return Build{}, fmt.Errorf("%w: size must be at least 1 byte", ErrInvalidUpload)
	}
	if lifetimeSeconds < minUploadLifetime || lifetimeSeconds > maxUploadLifetime {
		return Build{}, fmt.Errorf("%w: upload lifetime must be %d to %d seconds", ErrInvalidUpload, minUploadLifetime, maxUploadLifetime)
	}
	return b, nil
}

func checkRoom(ctx context.Context, repo Repository, organizationID string, f FileRef, b Build, maxSize, storageLimit int64) error {
	if b.Size > maxSize {
		return fmt.Errorf("%w: larger than %d bytes", ErrTooLarge, maxSize)
	}
	builds, err := repo.DeclaredBuilds(ctx, organizationID, f.ModelID)
	if err != nil {
		return err
	}
	if !declares(builds, b.Runtime, b.Quantization) {
		return fmt.Errorf("%w: model does not declare %s with %s", ErrInvalidUpload, b.Runtime, b.Quantization)
	}
	if err := checkFreeStorage(ctx, repo, organizationID, storageLimit, b.Size); err != nil {
		return err
	}
	return repo.CheckTagLimits(ctx, organizationID, f.ModelID, b.Size)
}

func DeleteBuild(ctx context.Context, repo Repository, organizationID string, f FileRef) error {
	if !f.valid() {
		return ErrNotFound
	}
	return repo.DeleteBuild(ctx, organizationID, f)
}
