package model

import (
	"context"
	"fmt"
	"time"
	"uuid"
)

const DefaultQuantization = "fp32"

var (
	runtimes      = []string{"onnxruntime", "litert", "executorch"}
	quantizations = []string{"fp32", "fp16", "int8", "int4"}
)

type Build struct {
	ID           string    `json:"id"`
	Runtime      string    `json:"runtime"`
	Quantization string    `json:"quantization"`
	Size         int64     `json:"size"`
	SHA256       string    `json:"sha256"`
	CreatedAt    time.Time `json:"created_at"`
	Object       string    `json:"-"`
}

func (b Build) validate() error {
	if err := oneOf(ErrInvalidUpload, "runtime", b.Runtime, runtimes); err != nil {
		return err
	}
	return oneOf(ErrInvalidUpload, "quantization", b.Quantization, quantizations)
}

func StartBuildUpload(ctx context.Context, repo Repository, storage Storage, organisationID string, f FileRef, b Build, maxSize, lifetimeSeconds int64) (UploadStatus, error) {
	if !f.valid() {
		return UploadStatus{}, ErrNotFound
	}
	if err := b.validate(); err != nil {
		return UploadStatus{}, err
	}
	sha256, err := parseSHA256(b.SHA256)
	if err != nil {
		return UploadStatus{}, err
	}
	builds, err := repo.DeclaredBuilds(ctx, organisationID, f.ModelID)
	if err != nil {
		return UploadStatus{}, err
	}
	if !declares(builds, b.Runtime, b.Quantization) {
		return UploadStatus{}, fmt.Errorf("%w: model does not declare %s with %s", ErrInvalidUpload, b.Runtime, b.Quantization)
	}
	b.ID, b.SHA256 = uuid.NewV7().String(), sha256
	f.BuildID = b.ID
	return start(ctx, storage, organisationID, f, b.Size, maxSize, lifetimeSeconds, func(expiresAt time.Time, u Upload) error {
		return repo.CreateBuild(ctx, organisationID, f, b, expiresAt, u)
	})
}

func ListBuilds(ctx context.Context, repo Repository, organisationID string, f FileRef) ([]Build, error) {
	if !f.valid() {
		return nil, ErrNotFound
	}
	return repo.ListBuilds(ctx, organisationID, f.ModelID, f.VersionID)
}
