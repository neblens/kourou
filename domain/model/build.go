package model

import (
	"context"
	"time"
)

const (
	KindExportModel = "export-model"
	BuildPending    = "pending"
)

type Build struct {
	ID           string    `json:"id"`
	Runtime      string    `json:"runtime"`
	Quantization string    `json:"quantization"`
	ProfileID    *string   `json:"profile_id"`
	State        string    `json:"state"`
	CreatedAt    time.Time `json:"created_at"`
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
