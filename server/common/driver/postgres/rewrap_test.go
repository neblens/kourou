package postgres

import (
	"context"
	"testing"
	"time"
)

func TestAnInstallHoldsWrappedKeysOnceABuildOrASubscriptionSecretIsEncrypted(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		encrypt func(t *testing.T) *DB
	}{
		{"nothing encrypted", func(t *testing.T) *DB {
			db, _ := migratedDatabase(t)
			return db
		}},
		{"an encrypted build", func(t *testing.T) *DB {
			db, repo, orgID, modelID := modelSchema(t)
			f, _ := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))
			if _, err := db.pool.Exec(ctx, "UPDATE api.builds SET data_key = 'wrapped' WHERE id = $1", f.BuildID); err != nil {
				t.Fatal(err)
			}
			return db
		}},
		{"an encrypted subscription secret", func(t *testing.T) *DB {
			db, _ := migratedDatabase(t)
			if _, err := subscriptionsOf(db).Create(ctx, defaultOrganization(t, db), "https://receiver.example", "", "wrapped", 1); err != nil {
				t.Fatal(err)
			}
			return db
		}},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := tt.encrypt(t)

			found, err := db.HasWrappedKeys(ctx)

			if want := i > 0; err != nil || found != want {
				t.Fatalf("HasWrappedKeys = %v, %v, want %v", found, err, want)
			}
		})
	}
}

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

	if found, err := db.HasWrappedKeys(ctx); cancelErr != nil || sweepErr != nil || err != nil || found {
		t.Fatalf("cancel = %v, sweep = %v, then HasWrappedKeys = %v, %v, want no error and false", cancelErr, sweepErr, found, err)
	}
}
