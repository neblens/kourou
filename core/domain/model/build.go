package model

import (
	"context"
	"time"
)

const (
	KindExportModel = "export-model"
	BuildPending    = "pending"
	BuildReady      = "ready"
	BuildFailed     = "failed"
	FileBuild       = "build"
)

type Build struct {
	ID            string    `json:"id"`
	VersionID     string    `json:"version_id"`
	Runtime       string    `json:"runtime"`
	Quantization  string    `json:"quantization"`
	ProfileID     *string   `json:"profile_id"`
	State         string    `json:"state"`
	Size          int64     `json:"size,omitempty"`
	SHA256        string    `json:"sha256,omitempty"`
	FailureReason string    `json:"failure_reason,omitempty"`
	CreatedAt     time.Time `json:"created_at"`
	Object        string    `json:"-"`
}

type ExportRequest struct {
	BuildID string `json:"build_id"`
}

func ListBuilds(ctx context.Context, repo Repository, organisationID, modelID, versionID string) ([]Build, error) {
	if !validID(modelID) || !validID(versionID) {
		return nil, ErrNotFound
	}
	return repo.ListBuilds(ctx, organisationID, modelID, versionID)
}
