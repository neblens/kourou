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

	"github.com/neblens/kourou/core/domain/model"
)

func defaultOrganisation(t *testing.T, db *DB) string {
	t.Helper()
	var id string
	if err := db.pool.QueryRow(context.Background(), "SELECT id FROM organisations WHERE name = 'default'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

var onnxBuild = []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32"}}}

func modelSchema(t *testing.T) (*DB, model.Repository, string, string) {
	t.Helper()
	db, _ := migratedDatabase(t)
	repo, orgID := db.Models(), defaultOrganisation(t, db)
	m, err := repo.CreateModel(context.Background(), orgID, "detector", onnxBuild)
	if err != nil {
		t.Fatal(err)
	}
	return db, repo, orgID, m.ID
}

func pendingVersion(t *testing.T, repo model.Repository, orgID, modelID string, uploadExpiresAt time.Time) (model.Version, model.Upload) {
	t.Helper()
	v := model.Version{ID: uuid.NewV7().String(), Name: "v1", SHA256: "archive"}
	archive := model.Upload{Size: 10, Object: uuid.NewV7().String(), StorageUploadID: "storage-upload"}
	if err := repo.CreateVersion(context.Background(), orgID, modelID, v, uploadExpiresAt, archive); err != nil {
		t.Fatal(err)
	}
	return v, archive
}

func storedVersion(t *testing.T, repo model.Repository, orgID, modelID string) model.Version {
	t.Helper()
	v, archive := pendingVersion(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	stored, err := repo.StoreFile(context.Background(), model.FileRef{ModelID: modelID, VersionID: v.ID}, archive.Size, archive.Object)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

func pendingBuild(t *testing.T, repo model.Repository, orgID, modelID string, uploadExpiresAt time.Time) (model.FileRef, model.Upload) {
	t.Helper()
	v := storedVersion(t, repo, orgID, modelID)
	b := model.Build{ID: uuid.NewV7().String(), Runtime: "onnxruntime", Quantization: "fp32", SHA256: "build"}
	file := model.Upload{Size: 10, Object: uuid.NewV7().String(), StorageUploadID: "storage-upload"}
	f := model.FileRef{ModelID: modelID, VersionID: v.ID, BuildID: b.ID}
	if err := repo.CreateBuild(context.Background(), orgID, f, b, uploadExpiresAt, file); err != nil {
		t.Fatal(err)
	}
	return f, file
}

var fileKinds = []struct {
	file    string
	pending func(t *testing.T, repo model.Repository, orgID, modelID string, uploadExpiresAt time.Time) (model.FileRef, model.Upload)
	store   func(ctx context.Context, repo model.Repository, f model.FileRef, u model.Upload) error
}{
	{model.FileArchive, func(t *testing.T, repo model.Repository, orgID, modelID string, uploadExpiresAt time.Time) (model.FileRef, model.Upload) {
		v, archive := pendingVersion(t, repo, orgID, modelID, uploadExpiresAt)
		return model.FileRef{ModelID: modelID, VersionID: v.ID}, archive
	}, func(ctx context.Context, repo model.Repository, f model.FileRef, u model.Upload) error {
		_, err := repo.StoreFile(ctx, f, u.Size, u.Object)
		return err
	}},
	{model.FileBuild, pendingBuild, func(ctx context.Context, repo model.Repository, f model.FileRef, u model.Upload) error {
		_, err := repo.StoreBuild(ctx, f, u.Size, u.Object)
		return err
	}},
}

func TestUploadPastItsLifetimeIsCancelledBeforeTheSweep(t *testing.T) {
	ctx := context.Background()
	_, repo, orgID, modelID := modelSchema(t)
	for _, kind := range fileKinds {
		t.Run(kind.file, func(t *testing.T) {
			f, file := kind.pending(t, repo, orgID, modelID, time.Now().Add(-time.Minute))
			received := file
			received.Received = file.Size

			pending, pendingErr := repo.PendingFile(ctx, f)
			progressErr := repo.SaveProgress(ctx, f, 0, received)
			storeErr := kind.store(ctx, repo, f, file)

			if pendingErr != nil || !pending.Cancelled || !errors.Is(progressErr, model.ErrCancelled) || !errors.Is(storeErr, model.ErrCancelled) {
				t.Fatalf("cancelled = %v (%v), save progress = %v, store = %v, want true and upload cancelled twice", pending.Cancelled, pendingErr, progressErr, storeErr)
			}
		})
	}
}

func TestBuildPastItsLifetimeFreesItsRuntimeAndQuantizationAtOnce(t *testing.T) {
	ctx := context.Background()
	db, repo, orgID, modelID := modelSchema(t)
	expired, file := pendingBuild(t, repo, orgID, modelID, time.Now().Add(-time.Minute))
	again := model.FileRef{ModelID: modelID, VersionID: expired.VersionID, BuildID: uuid.NewV7().String()}
	b := model.Build{ID: again.BuildID, Runtime: "onnxruntime", Quantization: "fp32", SHA256: "build"}

	err := repo.CreateBuild(ctx, orgID, again, b, time.Now().Add(time.Hour), model.Upload{Size: 10, Object: uuid.NewV7().String(), StorageUploadID: "storage-upload"})

	if err != nil {
		t.Fatalf("CreateBuild = %v, want the expired build's pair free", err)
	}
	want := []model.Abandoned{{OrganisationID: orgID, VersionID: expired.VersionID, File: model.FileBuild, Object: file.Object, StorageUploadID: file.StorageUploadID}}
	if queued := queuedPurges(t, db); !reflect.DeepEqual(queued, want) {
		t.Fatalf("queued files = %+v, want the expired build's: %+v", queued, want)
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
		for _, kind := range fileKinds {
			f, file := kind.pending(t, repo, orgID, modelID, time.Now().Add(-time.Minute))
			want = append(want, model.Abandoned{OrganisationID: orgID, VersionID: f.VersionID, File: kind.file, Object: file.Object, StorageUploadID: file.StorageUploadID})
		}
	}
	slices.SortFunc(want, func(a, b model.Abandoned) int {
		return cmp.Or(strings.Compare(a.VersionID, b.VersionID), strings.Compare(a.File, b.File))
	})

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
