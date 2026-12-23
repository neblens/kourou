package postgres

import (
	"context"
	"testing"
	"time"
)

func TestAnEncryptedUploadCanceledOrExpiredLeavesNoWrappedKey(t *testing.T) {
	ctx := context.Background()
	db, repo, orgID, modelID := modelSchema(t)
	canceled, _ := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	pendingBuild(t, repo, orgID, modelID, time.Now().Add(-time.Minute))
	if _, err := db.pool.Exec(ctx, "UPDATE api.builds SET data_key = 'wrapped'"); err != nil {
		t.Fatal(err)
	}

	cancelErr := repo.CancelUpload(ctx, canceled)
	sweepErr := repo.CancelExpired(ctx, time.Now())

	var left int
	err := db.pool.QueryRow(ctx, "SELECT count(*) FROM api.builds WHERE data_key IS NOT NULL").Scan(&left)
	if cancelErr != nil || sweepErr != nil || err != nil || left != 0 {
		t.Fatalf("cancel = %v, sweep = %v, then wrapped keys left = %d, %v, want none", cancelErr, sweepErr, left, err)
	}
}
