package postgres

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/domain/model"
)

func defaultOrganisation(t *testing.T, db *DB) string {
	t.Helper()
	var id string
	if err := db.pool.QueryRow(context.Background(), "SELECT id FROM organisations WHERE name = 'default'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestUploadPastItsLifetimeIsCancelledBeforeTheSweep(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	repo, orgID := db.Models(), defaultOrganisation(t, db)
	m, err := repo.CreateModel(ctx, orgID, "detector")
	if err != nil {
		t.Fatal(err)
	}
	v := model.Version{ID: uuid.NewV7().String(), Name: "v1", ConfigSHA256: "config", WeightsSHA256: "weights"}
	config := model.Upload{File: model.FileConfig, Size: 10, Object: uuid.NewV7().String(), StorageUploadID: "storage-upload"}
	if err := repo.CreateVersion(ctx, orgID, m.ID, v, time.Now().Add(-time.Minute), []model.Upload{config}); err != nil {
		t.Fatal(err)
	}
	received := config
	received.Received = config.Size

	pending, pendingErr := repo.PendingVersion(ctx, m.ID, v.ID)
	progressErr := repo.SaveProgress(ctx, v.ID, 0, received)
	_, storeErr := repo.StoreFile(ctx, v.ID, model.FileConfig, config.Size, config.Object)

	if pendingErr != nil || !pending.Cancelled || !errors.Is(progressErr, model.ErrCancelled) || !errors.Is(storeErr, model.ErrCancelled) {
		t.Fatalf("cancelled = %v (%v), save progress = %v, store = %v, want true and upload cancelled twice", pending.Cancelled, pendingErr, progressErr, storeErr)
	}
}

func TestSweepReleasesFilesOfVersionsLeftPendingBeforeResumableUploads(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	for reverted := ""; reverted != "20261124120000_resumable_uploads"; {
		var err error
		if reverted, err = db.Down(ctx); err != nil {
			t.Fatal(err)
		}
	}
	orgID, modelID, versionID, object := defaultOrganisation(t, db), uuid.NewV7().String(), uuid.NewV7().String(), uuid.NewV7().String()
	_, err := db.pool.Exec(ctx, `WITH m AS (INSERT INTO models (id, organisation_id, name) VALUES ($2, $1, 'detector'))
		INSERT INTO versions (id, model_id, name, config_size, config_sha256, config_object, weights_sha256) VALUES ($3, $2, 'v1', 10, 'config', $4, 'weights')`, orgID, modelID, versionID, object)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	repo := db.Models()

	first, firstErr := repo.CancelExpired(ctx, time.Now().Add(time.Minute))
	releaseErr := repo.ReleaseFiles(ctx, versionID)
	second, secondErr := repo.CancelExpired(ctx, time.Now().Add(time.Minute))

	want := []model.Abandoned{{OrganisationID: orgID, VersionID: versionID, File: model.FileConfig, Object: object}}
	if err := errors.Join(firstErr, releaseErr, secondErr); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(first, want) || len(second) != 0 {
		t.Fatalf("abandoned = %+v then %+v, want %+v then nothing", first, second, want)
	}
}
