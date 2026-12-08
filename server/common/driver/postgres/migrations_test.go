package postgres

import (
	"context"
	"os"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/neblens/kourou/core/domain/model"
)

func emptySchema(t *testing.T) *DB {
	t.Helper()
	db, drop, err := OpenTestSchema(context.Background(), os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func assertOneDefaultOrganisation(t *testing.T, db *DB) {
	t.Helper()
	var count int
	var id string
	if err := db.pool.QueryRow(context.Background(), "SELECT count(*), coalesce(min(id::text), '') FROM organisations WHERE name = 'default'").Scan(&count, &id); err != nil {
		t.Fatal(err)
	}
	if u, err := uuid.Parse(id); count != 1 || err != nil || u[6]>>4 != 7 {
		t.Fatalf("default organisations = %d with id %q, want 1 with a UUID v7", count, id)
	}
}

func TestUpAppliesEveryMigrationOnceAndLeavesExactlyOneDefaultOrganisation(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)

	var wg sync.WaitGroup
	results := make(chan []string, 2)
	errs := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			applied, err := db.Up(ctx)
			results <- applied
			errs <- err
		})
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Up: %v", err)
		}
	}
	var applied []string
	for r := range results {
		applied = append(applied, r...)
	}
	slices.Sort(applied)
	again, err := db.Up(ctx)
	if err != nil {
		t.Fatalf("second Up: %v", err)
	}

	want := []string{"20261206120000_init", "20261208120000_drop_export_and_check", "20261208130000_uploaded_builds"}
	if !slices.Equal(applied, want) || len(again) != 0 {
		t.Fatalf("applied = %v then %v, want %v then none", applied, again, want)
	}
	assertOneDefaultOrganisation(t, db)
}

func downTo(t *testing.T, db *DB, target string) {
	t.Helper()
	for {
		reverted, err := db.Down(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if reverted == target || reverted == "" {
			return
		}
	}
}

func TestPendingUntilUp(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)

	before, err := db.Pending(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := db.Pending(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if !before || after {
		t.Fatalf("pending before Up = %v, after Up = %v, want true, false", before, after)
	}
}

func TestDownRevertsEveryMigrationAndUpReappliesThem(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}

	downTo(t, db, "")

	rows, err := db.pool.Query(ctx, "SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_name <> 'schema_migrations'")
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 0 {
		t.Fatalf("tables left after Down = %v, want none", tables)
	}
	if _, err := db.Up(ctx); err != nil {
		t.Fatalf("Up after Down: %v", err)
	}
	assertOneDefaultOrganisation(t, db)
}

func TestPendingRefusesADatabaseNewerThanTheBinary(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "INSERT INTO schema_migrations (version, name) VALUES ('29991231235959', 'future')"); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Pending(ctx); err == nil {
		t.Fatal("Pending = nil error, want an error")
	}
}

func TestResetRevertsKourouTablesOnlyAndReappliesEveryMigration(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "CREATE TABLE stray (id int)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "INSERT INTO organisations (id, name) VALUES ($1, 'acme')", uuid.NewV7().String()); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Reset(ctx); err != nil {
		t.Fatalf("Reset: %v", err)
	}

	var stray bool
	var organisations []string
	if err := db.pool.QueryRow(ctx, "SELECT to_regclass('stray') IS NOT NULL, (SELECT array_agg(name) FROM organisations)").Scan(&stray, &organisations); err != nil {
		t.Fatal(err)
	}
	if !stray || !slices.Equal(organisations, []string{"default"}) {
		t.Fatalf("stray table kept = %v, organisations = %v, want true, [default]", stray, organisations)
	}
}

func TestDroppingExportQueuesThePurgeOfEveryStoredBuild(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	downTo(t, db, "20261208120000_drop_export_and_check")
	organisationID, modelID, versionID, object := uuid.NewV7().String(), uuid.NewV7().String(), uuid.NewV7().String(), uuid.NewV7().String()
	seed := []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO organisations (id, name) VALUES ($1, 'acme')", []any{organisationID}},
		{"INSERT INTO models (id, organisation_id, name) VALUES ($1, $2, 'detector')", []any{modelID, organisationID}},
		{"INSERT INTO versions (id, model_id, name, size, sha256, object, upload_expires_at) VALUES ($1, $2, 'v1', 1, 'abc', $3, now())", []any{versionID, modelID, uuid.NewV7().String()}},
		{"INSERT INTO builds (id, version_id, runtime, quantization, state, size, sha256, object) VALUES ($1, $2, 'onnxruntime', 'none', 'ready', 1, 'def', $3)", []any{uuid.NewV7().String(), versionID, object}},
		{"INSERT INTO builds (id, version_id, runtime, quantization, state) VALUES ($1, $2, 'onnxruntime', 'int8', 'pending')", []any{uuid.NewV7().String(), versionID}},
	}
	for _, s := range seed {
		if _, err := db.pool.Exec(ctx, s.sql, s.args...); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}

	got := queuedPurges(t, db)
	want := []model.Abandoned{{OrganisationID: organisationID, VersionID: versionID, File: "build", Object: object}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("purged %+v, want %+v", got, want)
	}
}

func TestUploadedBuildsMigrationKeepsVersionUploadsAndPurgesBuildsOnRevert(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	downTo(t, db, "20261208130000_uploaded_builds")
	repo, orgID := db.Models(), defaultOrganisation(t, db)
	m, err := repo.CreateModel(ctx, orgID, "detector")
	if err != nil {
		t.Fatal(err)
	}
	pendingID, pendingObject := uuid.NewV7().String(), uuid.NewV7().String()
	if _, err := db.pool.Exec(ctx, "INSERT INTO versions (id, model_id, name, sha256, upload_expires_at) VALUES ($1, $2, 'v1', 'abc', now() + interval '1 hour')", pendingID, m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "INSERT INTO uploads (version_id, size, object, storage_upload_id) VALUES ($1, 10, $2, 'archive-upload')", pendingID, pendingObject); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	version := model.FileRef{ModelID: m.ID, VersionID: pendingID}
	resumed, resumeErr := repo.Upload(ctx, version)
	stored, _ := pendingBuild(t, repo, orgID, m.ID, time.Now().Add(time.Hour))
	if _, err := repo.StoreBuild(ctx, stored, 10, uuid.NewV7().String()); err != nil {
		t.Fatal(err)
	}
	half, halfUpload := pendingBuild(t, repo, orgID, m.ID, time.Now().Add(time.Hour))
	var storedObject string
	if err := db.pool.QueryRow(ctx, "SELECT object::text FROM builds WHERE id = $1", stored.BuildID).Scan(&storedObject); err != nil {
		t.Fatal(err)
	}

	downTo(t, db, "20261208130000_uploaded_builds")

	var kept int
	if err := db.pool.QueryRow(ctx, "SELECT count(*) FROM uploads WHERE version_id = $1", pendingID).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	got := queuedPurges(t, db)
	want := []model.Abandoned{
		{OrganisationID: orgID, VersionID: stored.VersionID, File: model.FileBuild, Object: storedObject},
		{OrganisationID: orgID, VersionID: half.VersionID, File: model.FileBuild, Object: halfUpload.Object, StorageUploadID: halfUpload.StorageUploadID},
	}
	if resumeErr != nil || resumed.Object != pendingObject || kept != 1 || !reflect.DeepEqual(got, want) {
		t.Fatalf("resumed upload = %+v (%v), kept after revert = %d, purged %+v, want object %s, 1 kept and %+v", resumed, resumeErr, kept, got, pendingObject, want)
	}
}

func TestRevertingTheExportDropQueuesACheckOfEveryStoredVersion(t *testing.T) {
	ctx := context.Background()
	db, repo, orgID, modelID := modelSchema(t)
	stored := storedVersion(t, repo, orgID, modelID)
	pendingVersion(t, repo, orgID, modelID, time.Now().Add(time.Hour))

	downTo(t, db, "20261208120000_drop_export_and_check")

	rows, err := db.pool.Query(ctx, "SELECT organisation_id::text, payload->>'version_id' FROM jobs WHERE kind = 'check-model'")
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ OrganisationID, VersionID string }])
	if err != nil {
		t.Fatal(err)
	}
	if want := []struct{ OrganisationID, VersionID string }{{orgID, stored.ID}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("queued checks = %+v, want only the stored version's: %+v", got, want)
	}
}
