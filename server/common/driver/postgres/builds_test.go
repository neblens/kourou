package postgres

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
)

func TestUploadStartWaitsForATagBeingSetAndCountsItsLimit(t *testing.T) {
	ctx := context.Background()
	db, repo, orgID, modelID := modelSchema(t)
	acme := model.Tag{Key: "project", Value: "acme"}
	if err := repo.SetTagLimit(ctx, orgID, acme, 5, 1); err != nil {
		t.Fatal(err)
	}
	v := newVersion(t, repo, orgID, modelID)
	tagging, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tagging.Rollback(ctx) }()
	var holder int
	if err := tagging.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&holder); err != nil {
		t.Fatal(err)
	}
	if _, err := tagging.Exec(ctx, "SELECT 1 FROM models WHERE id = $1 FOR NO KEY UPDATE", modelID); err != nil {
		t.Fatal(err)
	}
	if _, err := tagging.Exec(ctx, "INSERT INTO model_tags (model_id, key, value) VALUES ($1, $2, $3)", modelID, acme.Key, acme.Value); err != nil {
		t.Fatal(err)
	}
	b := model.Build{ID: uuid.NewV7().String(), Runtime: "onnxruntime", Quantization: "fp32", SHA256: "build"}
	f := model.FileRef{ModelID: modelID, VersionID: v.ID, BuildID: b.ID}
	started := make(chan error, 1)
	go func() {
		started <- repo.CreateBuild(ctx, orgID, f, b, time.Now().Add(time.Hour), model.Upload{Size: 10, Object: uuid.NewV7().String(), StorageUploadID: "storage-upload"}, organization.Unlimited, model.Idempotency{})
	}()
	waitUntilBlockedBy(t, db, holder)

	if err := tagging.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	err = <-started

	if want := "not enough storage: tag project=acme has a storage limit of 5 bytes, 5 left"; !errors.Is(err, model.ErrStorageLimit) || err.Error() != want {
		t.Fatalf("CreateBuild = %v, want %q", err, want)
	}
}

func TestAnOrganizationLimitsAtMostItsCapOfTagsButCanStillChangeOrLiftThem(t *testing.T) {
	ctx := context.Background()
	_, repo, orgID, _ := modelSchema(t)
	acme, beta := model.Tag{Key: "project", Value: "acme"}, model.Tag{Key: "project", Value: "beta"}
	if err := repo.SetTagLimit(ctx, orgID, acme, 5, 1); err != nil {
		t.Fatal(err)
	}

	refused := repo.SetTagLimit(ctx, orgID, beta, 5, 1)
	changed := repo.SetTagLimit(ctx, orgID, acme, 10, 1)
	lifted := repo.SetTagLimit(ctx, orgID, acme, organization.Unlimited, 1)
	freed := repo.SetTagLimit(ctx, orgID, beta, 5, 1)

	if !errors.Is(refused, model.ErrTooManyTagLimits) || changed != nil || lifted != nil || freed != nil {
		t.Fatalf("SetTagLimit = %v, %v, %v, %v, want %v then nil", refused, changed, lifted, freed, model.ErrTooManyTagLimits)
	}
}
