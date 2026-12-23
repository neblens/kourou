package postgres

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
)

func attach(db *DB, orgID, name string) error {
	_, err := db.Organizations().Update(context.Background(), orgID, organization.Patch{StorageLocation: &name})
	return err
}

func mustAttach(t *testing.T, db *DB, orgID, name string) {
	t.Helper()
	if err := attach(db, orgID, name); err != nil {
		t.Fatal(err)
	}
}

func waitUntilBlocked(t *testing.T, db *DB, sessions int) {
	t.Helper()
	var blocked int
	for range 500 {
		if err := db.pool.QueryRow(context.Background(), "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND cardinality(pg_blocking_pids(pid)) > 0").Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked == sessions {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("blocked sessions = %d, want %d", blocked, sessions)
}

func holding(t *testing.T, db *DB, sql string, args ...any) pgx.Tx {
	t.Helper()
	tx, err := db.pool.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
	return tx
}

func inBackground(call func() error) chan error {
	done := make(chan error, 1)
	go func() { done <- call() }()
	return done
}

func startIn(repo model.Repository, orgID string, f model.FileRef, location string) error {
	b := model.Build{ID: f.BuildID, Runtime: "onnxruntime", Quantization: "fp32", SHA256: "build", Location: location}
	u := model.Upload{Size: 10, Object: uuid.NewV7().String(), StorageUploadID: "storage-upload"}
	return repo.CreateBuild(context.Background(), orgID, f, b, time.Now().Add(time.Hour), u, organization.Unlimited, model.Idempotency{})
}

func TestAnUploadStartingWhileItsOrganizationChangesLocationNeverEndsInTheOldOne(t *testing.T) {
	tests := []struct {
		name  string
		block string
		order func(started, attached func() chan error, blocked func(int)) (upload, change chan error)
		start error
		move  error
	}{
		{"the change comes first", "SELECT 1 FROM admin.organizations FOR UPDATE", func(started, attached func() chan error, blocked func(int)) (upload, change chan error) {
			change = attached()
			blocked(1)
			return started(), change
		}, model.ErrLocationChanged, nil},
		{"the upload comes first", "LOCK TABLE api.uploads IN SHARE MODE", func(started, attached func() chan error, blocked func(int)) (upload, change chan error) {
			upload = started()
			blocked(1)
			return upload, attached()
		}, nil, organization.ErrHasBuilds},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, repo, orgID, modelID := modelSchema(t)
			declareLocation(t, db.pool.Config().ConnString())
			f := model.FileRef{ModelID: modelID, VersionID: newVersion(t, repo, orgID, modelID).ID, BuildID: uuid.NewV7().String()}
			block := holding(t, db, tt.block)
			started := func() chan error {
				return inBackground(func() error { return startIn(repo, orgID, f, model.DefaultLocation) })
			}
			attached := func() chan error { return inBackground(func() error { return attach(db, orgID, "acme-eu") }) }

			upload, change := tt.order(started, attached, func(n int) { waitUntilBlocked(t, db, n) })
			waitUntilBlocked(t, db, 2)
			if err := block.Commit(context.Background()); err != nil {
				t.Fatal(err)
			}

			if startErr, moveErr := <-upload, <-change; !errors.Is(startErr, tt.start) || !errors.Is(moveErr, tt.move) {
				t.Fatalf("upload start = %v and location change = %v, want %v and %v", startErr, moveErr, tt.start, tt.move)
			}
		})
	}
}

func TestALocationBeingAttachedIsNotDeletedAndOneBeingDeletedIsNotAttached(t *testing.T) {
	tests := []struct {
		name  string
		first string
		then  func(db *DB, orgID string) error
		want  error
	}{
		{"attached first", "UPDATE admin.organizations SET storage_location = 'acme-eu'", func(db *DB, _ string) error {
			return location.Delete(context.Background(), db.Locations(), "acme-eu")
		}, location.ErrInUse},
		{"deleted first", "DELETE FROM admin.storage_locations WHERE name = 'acme-eu'", func(db *DB, orgID string) error {
			return attach(db, orgID, "acme-eu")
		}, location.ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, url := migratedDatabase(t)
			orgID := defaultOrganization(t, db)
			declareLocation(t, url)
			admin := open(t, url, AdminRole)
			first := holding(t, db, tt.first)

			second := inBackground(func() error { return tt.then(admin, orgID) })
			waitUntilBlocked(t, db, 1)
			if err := first.Commit(context.Background()); err != nil {
				t.Fatal(err)
			}

			if err := <-second; !errors.Is(err, tt.want) {
				t.Fatalf("second = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestRollingBackOrganizationLocationsIsRefusedWhileOneIsAttached(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name     string
		attached string
		refused  bool
	}{{"attached", "acme-eu", true}, {"detached", model.DefaultLocation, false}} {
		t.Run(tt.name, func(t *testing.T) {
			db, url := migratedDatabase(t)
			orgID := defaultOrganization(t, db)
			declareLocation(t, url)
			mustAttach(t, db, orgID, "acme-eu")
			mustAttach(t, db, orgID, tt.attached)
			revertAfter(t, db, "20270109120000")

			_, err := db.Down(ctx)

			if reverted := schemaVersion(t, db) != "20270109120000"; (err != nil) != tt.refused || reverted == tt.refused {
				t.Fatalf("Down = %v with the migration reverted = %v, want refused = %v", err, reverted, tt.refused)
			}
		})
	}
}

func TestAnOrganizationsUploadsGoToItsLocationAndRegion(t *testing.T) {
	ctx := context.Background()
	db, url := migratedDatabase(t)
	orgID := defaultOrganization(t, db)
	declareLocation(t, url)
	admin, repo := open(t, url, AdminRole), modelsOf(open(t, url, APIRole))

	before, beforeErr := repo.StorageLocation(ctx, orgID)
	mustAttach(t, admin, orgID, "acme-eu")
	after, afterErr := repo.StorageLocation(ctx, orgID)

	if err := errors.Join(beforeErr, afterErr); err != nil {
		t.Fatal(err)
	}
	got, want := []model.StorageLocation{before, after}, []model.StorageLocation{{Name: model.DefaultLocation}, {Name: "acme-eu", Region: location.DefaultRegion}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("locations = %+v, want %+v", got, want)
	}
}
