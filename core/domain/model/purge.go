package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/neblens/kourou/core/domain/job"
)

const KindPurgeFiles = "purge-files"

func DeleteModel(ctx context.Context, repo Repository, organisationID, modelID string) error {
	if !validID(modelID) {
		return ErrNotFound
	}
	return repo.DeleteModel(ctx, organisationID, modelID)
}

func PurgeFiles(storage Storage) job.Handler {
	return func(ctx context.Context, j job.Job) error {
		var files []Abandoned
		if err := json.Unmarshal(j.Payload, &files); err != nil {
			return fmt.Errorf("decode files to purge: %w", err)
		}
		var errs []error
		// shortcut: a chunk still in flight when its upload is aborted can leave one orphan part in storage, expire stale multipart uploads with a bucket lifecycle rule once that cost shows.
		for _, f := range files {
			key := objectKey(j.OrganisationID, f.VersionID, f.File, f.Object)
			if f.StorageUploadID != "" {
				if err := storage.AbortUpload(ctx, key, f.StorageUploadID); err != nil {
					errs = append(errs, err)
					continue
				}
			}
			errs = append(errs, storage.Delete(ctx, key))
		}
		return errors.Join(errs...)
	}
}
