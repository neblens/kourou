package model

import (
	"context"
	"fmt"
	"slices"
	"time"
	"uuid"

	"go.opentelemetry.io/otel/log"
)

const DefaultQuantization = "fp32"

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
	Object       string    `json:"-"`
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

func StartBuildUpload(ctx context.Context, logs log.LoggerProvider, repo Repository, storage Storage, organizationID string, f FileRef, b Build, maxSize, storageLimit, lifetimeSeconds int64) (UploadStatus, error) {
	if !f.validVersion() {
		return UploadStatus{}, ErrNotFound
	}
	b, err := b.parse()
	if err != nil {
		return UploadStatus{}, err
	}
	sha256, err := parseSHA256(b.SHA256)
	if err != nil {
		return UploadStatus{}, err
	}
	if b.Size < 1 {
		return UploadStatus{}, fmt.Errorf("%w: size must be at least 1 byte", ErrInvalidUpload)
	}
	if lifetimeSeconds < minUploadLifetime || lifetimeSeconds > maxUploadLifetime {
		return UploadStatus{}, fmt.Errorf("%w: upload lifetime must be %d to %d seconds", ErrInvalidUpload, minUploadLifetime, maxUploadLifetime)
	}
	if b.Size > maxSize {
		return UploadStatus{}, fmt.Errorf("%w: larger than %d bytes", ErrTooLarge, maxSize)
	}
	builds, err := repo.DeclaredBuilds(ctx, organizationID, f.ModelID)
	if err != nil {
		return UploadStatus{}, err
	}
	if !declares(builds, b.Runtime, b.Quantization) {
		return UploadStatus{}, fmt.Errorf("%w: model does not declare %s with %s", ErrInvalidUpload, b.Runtime, b.Quantization)
	}
	if err := checkFreeStorage(ctx, repo, organizationID, storageLimit, b.Size); err != nil {
		return UploadStatus{}, err
	}
	if err := repo.CheckTagLimits(ctx, organizationID, f.ModelID, b.Size); err != nil {
		return UploadStatus{}, err
	}
	b.ID, b.SHA256 = uuid.NewV7().String(), sha256
	f.BuildID = b.ID
	object := uuid.NewV7().String()
	key := f.objectKey(organizationID, object)
	uploadID, err := storage.CreateUpload(ctx, key)
	if err != nil {
		return UploadStatus{}, err
	}
	expiresAt := time.Now().Add(time.Duration(lifetimeSeconds) * time.Second).Truncate(time.Second).UTC()
	if err := repo.CreateBuild(ctx, organizationID, f, b, expiresAt, Upload{Size: b.Size, Object: object, StorageUploadID: uploadID}, storageLimit); err != nil {
		abort(ctx, logs, storage, key, uploadID)
		return UploadStatus{}, err
	}
	return UploadStatus{ID: f.BuildID, UploadExpiresAt: expiresAt, File: f}, nil
}

func DeleteBuild(ctx context.Context, repo Repository, organizationID string, f FileRef) error {
	if !f.valid() {
		return ErrNotFound
	}
	return repo.DeleteBuild(ctx, organizationID, f)
}
