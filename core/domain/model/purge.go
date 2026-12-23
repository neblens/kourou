package model

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/neblens/kourou/core/domain/job"
)

const KindPurgeFiles = "purge-files"

func DeleteModel(ctx context.Context, repo Repository, organizationID, modelID string) error {
	if !ValidID(modelID) {
		return ErrNotFound
	}
	return repo.DeleteModel(ctx, organizationID, modelID)
}

func PurgeFiles(storageAt Resolver[Storage]) job.Handler {
	return func(ctx context.Context, j job.Job) error {
		var files []Abandoned
		if err := json.Unmarshal(j.Payload, &files); err != nil {
			return fmt.Errorf("decode files to purge: %w", err)
		}
		storage, err := storageAt(ctx, cmp.Or(files[0].Location, DefaultLocation))
		if err != nil {
			return err
		}
		var failed []error
		for _, f := range files {
			err := f.purge(ctx, storage, j.OrganizationID)
			if errors.Is(err, ErrBucketGone) {
				return job.GiveUp(err)
			}
			failed = append(failed, err)
			if errors.Is(err, ErrNoAnswer) {
				break
			}
		}
		return errors.Join(failed...)
	}
}

// shortcut: a chunk still in flight when its upload is aborted can leave one orphan part in storage, expire stale multipart uploads with a bucket lifecycle rule once that cost shows.
func (f Abandoned) purge(ctx context.Context, storage Storage, organizationID string) error {
	key := objectKey(organizationID, f.VersionID, f.Object)
	if f.StorageUploadID != "" {
		if err := storage.AbortUpload(ctx, key, f.StorageUploadID); err != nil {
			return err
		}
	}
	return storage.Delete(ctx, key)
}
