package postgres

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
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

func modelSchema(t *testing.T) (*DB, model.Repository, string, string) {
	t.Helper()
	db := emptySchema(t)
	if _, err := db.Up(context.Background()); err != nil {
		t.Fatal(err)
	}
	repo, orgID := db.Models(), defaultOrganisation(t, db)
	m, err := repo.CreateModel(context.Background(), orgID, "detector")
	if err != nil {
		t.Fatal(err)
	}
	return db, repo, orgID, m.ID
}

func pendingVersion(t *testing.T, repo model.Repository, orgID, modelID string, uploadExpiresAt time.Time) (model.Version, model.Upload) {
	t.Helper()
	v := model.Version{ID: uuid.NewV7().String(), Name: "v1", ConfigSHA256: "config", WeightsSHA256: "weights"}
	config := model.Upload{File: model.FileConfig, Size: 10, Object: uuid.NewV7().String(), StorageUploadID: "storage-upload"}
	if err := repo.CreateVersion(context.Background(), orgID, modelID, v, uploadExpiresAt, []model.Upload{config}); err != nil {
		t.Fatal(err)
	}
	return v, config
}

func TestUploadPastItsLifetimeIsCancelledBeforeTheSweep(t *testing.T) {
	ctx := context.Background()
	_, repo, orgID, modelID := modelSchema(t)
	v, config := pendingVersion(t, repo, orgID, modelID, time.Now().Add(-time.Minute))
	received := config
	received.Received = config.Size

	pending, pendingErr := repo.PendingVersion(ctx, modelID, v.ID)
	progressErr := repo.SaveProgress(ctx, v.ID, 0, received)
	_, storeErr := repo.StoreFile(ctx, v.ID, model.FileConfig, config.Size, config.Object)

	if pendingErr != nil || !pending.Cancelled || !errors.Is(progressErr, model.ErrCancelled) || !errors.Is(storeErr, model.ErrCancelled) {
		t.Fatalf("cancelled = %v (%v), save progress = %v, store = %v, want true and upload cancelled twice", pending.Cancelled, pendingErr, progressErr, storeErr)
	}
}

func waitUntilBlockedBy(t *testing.T, db *DB, holder int) {
	t.Helper()
	for range 500 {
		var blocked bool
		if err := db.pool.QueryRow(context.Background(), "SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid)))", holder).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no session blocked behind the holder")
}

func TestModelDeletionChosenAsADeadlockVictimIsRetried(t *testing.T) {
	ctx := context.Background()
	db, repo, orgID, modelID := modelSchema(t)
	v, _ := pendingVersion(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	other, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Rollback(ctx) }()
	var holder int
	if err := other.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&holder); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Exec(ctx, "SELECT 1 FROM uploads WHERE version_id = $1 FOR UPDATE", v.ID); err != nil {
		t.Fatal(err)
	}
	deleted := make(chan error, 1)
	go func() {
		deleted <- repo.DeleteModel(ctx, orgID, modelID)
	}()
	waitUntilBlockedBy(t, db, holder)

	_, lockErr := other.Exec(ctx, "SELECT 1 FROM versions WHERE id = $1 FOR UPDATE", v.ID)
	commitErr := other.Commit(ctx)
	deleteErr := <-deleted

	if err := errors.Join(lockErr, commitErr, deleteErr); err != nil {
		t.Fatalf("deadlocked deletion = %v, want it retried once the other transaction ends", err)
	}
	if models, err := repo.ListModels(ctx, orgID, model.Tag{}); err != nil || len(models) != 0 {
		t.Fatalf("models = %+v (%v), want none", models, err)
	}
}

func queuedPurges(t *testing.T, db *DB) []model.Abandoned {
	t.Helper()
	var queued []model.Abandoned
	for j, ok := claim(t, db.Jobs(), model.KindPurgeFiles, time.Minute); ok; j, ok = claim(t, db.Jobs(), model.KindPurgeFiles, time.Minute) {
		var files []model.Abandoned
		if err := json.Unmarshal(j.Payload, &files); err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			f.OrganisationID = j.OrganisationID
			queued = append(queued, f)
		}
	}
	slices.SortFunc(queued, func(a, b model.Abandoned) int {
		return cmp.Or(strings.Compare(a.VersionID, b.VersionID), strings.Compare(a.File, b.File))
	})
	return queued
}

func TestConcurrentSweepsQueueEachExpiredUploadsFilesOnce(t *testing.T) {
	ctx := context.Background()
	db, repo, orgID, modelID := modelSchema(t)
	var want []model.Abandoned
	for range 2 {
		v, config := pendingVersion(t, repo, orgID, modelID, time.Now().Add(-time.Minute))
		want = append(want, model.Abandoned{OrganisationID: orgID, VersionID: v.ID, File: config.File, Object: config.Object, StorageUploadID: config.StorageUploadID})
	}

	var wg sync.WaitGroup
	errs := make([]error, 5)
	for i := range errs {
		wg.Go(func() { errs[i] = repo.CancelExpired(ctx, time.Now()) })
	}
	wg.Wait()

	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if queued := queuedPurges(t, db); !reflect.DeepEqual(queued, want) {
		t.Fatalf("queued files = %+v, want each expired upload's once: %+v", queued, want)
	}
}

func TestPurgeJobCarriesAtMostOneBatchOfFiles(t *testing.T) {
	db, repo, orgID, modelID := modelSchema(t)
	for range purgeBatchSize + 1 {
		pendingVersion(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	}

	if err := repo.DeleteModel(context.Background(), orgID, modelID); err != nil {
		t.Fatalf("DeleteModel = %v", err)
	}

	var sizes []int
	for j, ok := claim(t, db.Jobs(), model.KindPurgeFiles, time.Minute); ok; j, ok = claim(t, db.Jobs(), model.KindPurgeFiles, time.Minute) {
		var files []model.Abandoned
		if err := json.Unmarshal(j.Payload, &files); err != nil {
			t.Fatal(err)
		}
		sizes = append(sizes, len(files))
	}
	slices.Sort(sizes)
	if want := []int{1, purgeBatchSize}; !slices.Equal(sizes, want) {
		t.Fatalf("files per job = %v, want %v", sizes, want)
	}
}
