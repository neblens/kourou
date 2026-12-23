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

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/log/noop"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
)

func defaultOrganization(t *testing.T, db *DB) string {
	t.Helper()
	var id string
	if err := db.pool.QueryRow(context.Background(), "SELECT id FROM organizations WHERE name = 'default'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

var onnxBuild = []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32"}}}

func modelsOf(db *DB) model.Repository {
	return db.Models(noop.NewLoggerProvider(), organization.MinPendingNotifications)
}

func modelSchema(t *testing.T) (*DB, model.Repository, string, string) {
	t.Helper()
	db, _ := migratedDatabase(t)
	repo, orgID := modelsOf(db), defaultOrganization(t, db)
	m, err := repo.CreateModel(context.Background(), orgID, "detector", "detector", onnxBuild, nil, model.Idempotency{})
	if err != nil {
		t.Fatal(err)
	}
	return db, repo, orgID, m.ID
}

func newVersion(t *testing.T, repo model.Repository, orgID, modelID string) model.Version {
	t.Helper()
	v, err := repo.CreateVersion(context.Background(), orgID, modelID, model.Version{ID: uuid.NewV7().String(), Name: uuid.NewV7().String()}, model.Idempotency{})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func pendingBuild(t *testing.T, repo model.Repository, orgID, modelID string, uploadExpiresAt time.Time) (model.FileRef, model.Upload) {
	t.Helper()
	return pendingBuildAt(t, model.DefaultLocation, repo, orgID, modelID, uploadExpiresAt)
}

func pendingBuildAt(t *testing.T, location string, repo model.Repository, orgID, modelID string, uploadExpiresAt time.Time) (model.FileRef, model.Upload) {
	t.Helper()
	v := newVersion(t, repo, orgID, modelID)
	b := model.Build{ID: uuid.NewV7().String(), Runtime: "onnxruntime", Quantization: "fp32", SHA256: "build", Location: location}
	file := model.Upload{Size: 10, Object: uuid.NewV7().String(), StorageUploadID: "storage-upload"}
	f := model.FileRef{ModelID: modelID, VersionID: v.ID, BuildID: b.ID}
	if err := repo.CreateBuild(context.Background(), orgID, f, b, uploadExpiresAt, file, organization.Unlimited, model.Idempotency{}); err != nil {
		t.Fatal(err)
	}
	return f, file
}

func TestUploadPastItsLifetimeIsCanceledBeforeTheSweep(t *testing.T) {
	ctx := context.Background()
	_, repo, orgID, modelID := modelSchema(t)
	f, file := pendingBuild(t, repo, orgID, modelID, time.Now().Add(-time.Minute))
	received := file
	received.Received = file.Size

	pending, pendingErr := repo.PendingFile(ctx, f)
	progressErr := repo.SaveProgress(ctx, f, 0, received)
	_, storeErr := repo.StoreBuild(ctx, f, file.Size, file.Object)

	if pendingErr != nil || !pending.Canceled || !errors.Is(progressErr, model.ErrCanceled) || !errors.Is(storeErr, model.ErrCanceled) {
		t.Fatalf("canceled = %v (%v), save progress = %v, store = %v, want true and upload canceled twice", pending.Canceled, pendingErr, progressErr, storeErr)
	}
}

func TestUploadPastItsLifetimeHoldsOnlyItsReceivedBytesUntilTheSweep(t *testing.T) {
	ctx := context.Background()
	db, repo, orgID, modelID := modelSchema(t)
	expired, _ := pendingBuild(t, repo, orgID, modelID, time.Now().Add(-time.Minute))
	if _, err := db.pool.Exec(ctx, "UPDATE api.uploads SET received = 4 WHERE id = $1", expired.BuildID); err != nil {
		t.Fatal(err)
	}
	_, live := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))

	used, err := repo.UsedStorage(ctx, orgID)

	if want := live.Size + 4; err != nil || used != want {
		t.Fatalf("used storage = %d (%v), want %d", used, err, want)
	}
}

func TestBuildPastItsLifetimeFreesItsRuntimeAndQuantizationAtOnce(t *testing.T) {
	ctx := context.Background()
	db, repo, orgID, modelID := modelSchema(t)
	expired, file := pendingBuild(t, repo, orgID, modelID, time.Now().Add(-time.Minute))
	again := model.FileRef{ModelID: modelID, VersionID: expired.VersionID, BuildID: uuid.NewV7().String()}
	b := model.Build{ID: again.BuildID, Runtime: "onnxruntime", Quantization: "fp32", SHA256: "build", Location: model.DefaultLocation}

	err := repo.CreateBuild(ctx, orgID, again, b, time.Now().Add(time.Hour), model.Upload{Size: 10, Object: uuid.NewV7().String(), StorageUploadID: "storage-upload"}, organization.Unlimited, model.Idempotency{})

	if err != nil {
		t.Fatalf("CreateBuild = %v, want the expired build's pair free", err)
	}
	want := []model.Abandoned{{OrganizationID: orgID, VersionID: expired.VersionID, Object: file.Object, StorageUploadID: file.StorageUploadID, Location: model.DefaultLocation}}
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
	f, _ := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	// Postgres checks a waiter for a deadlock once, deadlock_timeout after it blocks: the deletion checks after 3s, so this transaction has blocked by then, and this transaction never checks first.
	cfg := db.pool.Config()
	cfg.ConnConfig.RuntimeParams["deadlock_timeout"] = "3s"
	deleting, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(deleting.Close)
	other, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Rollback(ctx) }()
	if _, err := other.Exec(ctx, "SET LOCAL deadlock_timeout = '1min'"); err != nil {
		t.Fatal(err)
	}
	var holder int
	if err := other.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&holder); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Exec(ctx, "SELECT 1 FROM uploads WHERE id = $1 FOR UPDATE", f.BuildID); err != nil {
		t.Fatal(err)
	}
	deleted := make(chan error, 1)
	go func() {
		deleted <- (&DB{pool: deleting}).Models(noop.NewLoggerProvider(), organization.MinPendingNotifications).DeleteModel(ctx, orgID, modelID)
	}()
	waitUntilBlockedBy(t, db, holder)

	_, lockErr := other.Exec(ctx, "SELECT 1 FROM versions WHERE id = $1 FOR UPDATE", f.VersionID)
	commitErr := other.Commit(ctx)
	deleteErr := <-deleted

	if err := errors.Join(lockErr, commitErr, deleteErr); err != nil {
		t.Fatalf("deadlocked deletion = %v, want it retried once the other transaction ends", err)
	}
	if models, err := repo.ListModels(ctx, orgID, model.Tag{}, "", 100); err != nil || len(models) != 0 {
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
			f.OrganizationID = j.OrganizationID
			queued = append(queued, f)
		}
	}
	slices.SortFunc(queued, func(a, b model.Abandoned) int {
		return cmp.Or(strings.Compare(a.VersionID, b.VersionID), strings.Compare(a.Object, b.Object))
	})
	return queued
}

func TestConcurrentSweepsQueueEachExpiredUploadsFilesOnce(t *testing.T) {
	ctx := context.Background()
	db, repo, orgID, modelID := modelSchema(t)
	var want []model.Abandoned
	for range 2 {
		f, file := pendingBuild(t, repo, orgID, modelID, time.Now().Add(-time.Minute))
		want = append(want, model.Abandoned{OrganizationID: orgID, VersionID: f.VersionID, Object: file.Object, StorageUploadID: file.StorageUploadID, Location: model.DefaultLocation})
	}
	slices.SortFunc(want, func(a, b model.Abandoned) int {
		return cmp.Or(strings.Compare(a.VersionID, b.VersionID), strings.Compare(a.Object, b.Object))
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
		pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))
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
