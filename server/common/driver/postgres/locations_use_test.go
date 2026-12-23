package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
	"go.opentelemetry.io/otel/log/noop"
)

func finishPurges(t *testing.T, db *DB) {
	t.Helper()
	done := func(context.Context, job.Job) error { return nil }
	if err := job.Drain(context.Background(), noop.NewLoggerProvider(), db.Jobs(), time.Minute, map[string]job.Handler{model.KindPurgeFiles: done}); err != nil {
		t.Fatal(err)
	}
}

func TestWithoutAMasterKeyDeclaringIsRefusedWhileAnEncryptedLocationRemains(t *testing.T) {
	masterKey, _ := transittest.NewKeys(t)
	_, url := migratedDatabase(t)
	declare(t, url, masterKey)

	refused := declareAs(t, url, nil, "acme-us")
	replacePairs(t, url, nil, location.CredentialPairs{API: &typedAPI, Devices: &typedDevices})
	accepted := declareAs(t, url, nil, "acme-us")

	if !errors.Is(refused, location.ErrUnprotected) || accepted != nil {
		t.Fatalf("declaring = %v, then once no pair is encrypted = %v, want it refused as unprotected then accepted", refused, accepted)
	}
}

func TestALocationIsDeletedOnlyOnceItsFilesAreRemoved(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		hold    func(repo model.Repository, f model.FileRef, u model.Upload) error
		release func(repo model.Repository, orgID string, f model.FileRef) error
	}{
		{"a stored build", func(repo model.Repository, f model.FileRef, u model.Upload) error {
			_, err := repo.StoreBuild(ctx, f, u.Size, u.Object)
			return err
		}, func(repo model.Repository, orgID string, f model.FileRef) error {
			return repo.DeleteBuild(ctx, orgID, f)
		}},
		{"an upload", func(model.Repository, model.FileRef, model.Upload) error { return nil }, func(repo model.Repository, _ string, f model.FileRef) error {
			return repo.CancelUpload(ctx, f)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owner, repo, orgID, modelID := modelSchema(t)
			url := owner.pool.Config().ConnString()
			declare(t, url, nil)
			admin := open(t, url, AdminRole).Locations()
			f, u := pendingBuildAt(t, "acme-eu", repo, orgID, modelID, time.Now().Add(time.Hour))
			if err := tt.hold(repo, f, u); err != nil {
				t.Fatal(err)
			}

			held := location.Delete(ctx, admin, "acme-eu")
			if err := tt.release(repo, orgID, f); err != nil {
				t.Fatal(err)
			}
			pending := location.Delete(ctx, admin, "acme-eu")
			finishPurges(t, owner)
			removed := location.Delete(ctx, admin, "acme-eu")

			want := "storage location in use: it holds files of default (" + orgID + "): have them delete their builds and cancel their uploads, then retry once their files are removed"
			for state, err := range map[string]error{"held": held, "pending removal": pending} {
				if !errors.Is(err, location.ErrInUse) || err.Error() != want {
					t.Errorf("delete with files %s = %v, want %q", state, err, want)
				}
			}
			if removed != nil {
				t.Errorf("delete with files removed = %v, want none", removed)
			}
		})
	}
}

func TestRollingBackBuildLocationsIsRefusedWhileANamedLocationHoldsFiles(t *testing.T) {
	ctx := context.Background()
	const buildLocations = "20270108120000"
	tests := []struct {
		name    string
		prepare func(db *DB, repo model.Repository, f model.FileRef) error
		refused bool
	}{
		{"an upload", func(*DB, model.Repository, model.FileRef) error { return nil }, true},
		{"a pending removal", func(_ *DB, repo model.Repository, f model.FileRef) error { return repo.CancelUpload(ctx, f) }, true},
		{"an unused location", func(db *DB, repo model.Repository, f model.FileRef) error {
			err := repo.CancelUpload(ctx, f)
			finishPurges(t, db)
			return err
		}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, repo, orgID, modelID := modelSchema(t)
			declare(t, db.pool.Config().ConnString(), nil)
			f, _ := pendingBuildAt(t, "acme-eu", repo, orgID, modelID, time.Now().Add(time.Hour))
			if err := tt.prepare(db, repo, f); err != nil {
				t.Fatal(err)
			}
			revertAfter(t, db, buildLocations)

			_, err := db.Down(ctx)

			if kept := columnExists(t, db, "builds", "location"); (err != nil) != tt.refused || kept != tt.refused {
				t.Fatalf("Down = %v with the location column kept = %v, want refused = %v", err, kept, tt.refused)
			}
		})
	}
}
