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
	if err := repo.SetTagLimits(ctx, orgID, acme, model.TagLimits{Storage: new(int64(5))}, 1); err != nil {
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
	b := model.Build{ID: uuid.NewV7().String(), Runtime: "onnxruntime", Quantization: "fp32", SHA256: "build", Location: model.DefaultLocation}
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
	if err := repo.SetTagLimits(ctx, orgID, acme, model.TagLimits{Storage: new(int64(5))}, 1); err != nil {
		t.Fatal(err)
	}

	refused := repo.SetTagLimits(ctx, orgID, beta, model.TagLimits{Storage: new(int64(5))}, 1)
	changed := repo.SetTagLimits(ctx, orgID, acme, model.TagLimits{Storage: new(int64(10))}, 1)
	liftedAtTheCap := repo.SetTagLimits(ctx, orgID, beta, model.TagLimits{Download: new(organization.Unlimited)}, 1)
	lifted := repo.SetTagLimits(ctx, orgID, acme, model.TagLimits{Storage: new(organization.Unlimited)}, 1)
	freed := repo.SetTagLimits(ctx, orgID, beta, model.TagLimits{Storage: new(int64(5))}, 1)

	if !errors.Is(refused, model.ErrTooManyTagLimits) || errors.Join(changed, liftedAtTheCap, lifted, freed) != nil {
		t.Fatalf("SetTagLimits = %v, %v, %v, %v, %v, want %v then nil", refused, changed, liftedAtTheCap, lifted, freed, model.ErrTooManyTagLimits)
	}
}

func TestATagKeepsItsPlaceUnderTheCapUntilItsLastLimitIsLifted(t *testing.T) {
	ctx := context.Background()
	_, repo, orgID, _ := modelSchema(t)
	acme, beta := model.Tag{Key: "project", Value: "acme"}, model.Tag{Key: "project", Value: "beta"}
	if err := repo.SetTagLimits(ctx, orgID, acme, model.TagLimits{Storage: new(int64(5)), Download: new(int64(7))}, 1); err != nil {
		t.Fatal(err)
	}

	storageLifted := repo.SetTagLimits(ctx, orgID, acme, model.TagLimits{Storage: new(organization.Unlimited)}, 1)
	refused := repo.SetTagLimits(ctx, orgID, beta, model.TagLimits{Storage: new(int64(5))}, 1)
	downloadLifted := repo.SetTagLimits(ctx, orgID, acme, model.TagLimits{Download: new(organization.Unlimited)}, 1)
	freed := repo.SetTagLimits(ctx, orgID, beta, model.TagLimits{Storage: new(int64(5))}, 1)

	if !errors.Is(refused, model.ErrTooManyTagLimits) || errors.Join(storageLifted, downloadLifted, freed) != nil {
		t.Fatalf("SetTagLimits = %v, %v, %v, %v, want nil, %v, then nil", storageLifted, refused, downloadLifted, freed, model.ErrTooManyTagLimits)
	}
}

func TestATagWhoseLimitIsRefusedAtTheCapIsNotSet(t *testing.T) {
	ctx := context.Background()
	_, repo, orgID, modelID := modelSchema(t)
	if err := repo.SetTagLimits(ctx, orgID, model.Tag{Key: "project", Value: "acme"}, model.TagLimits{Storage: new(int64(5))}, 1); err != nil {
		t.Fatal(err)
	}

	err := repo.SetTag(ctx, orgID, modelID, model.Tag{Key: "project", Value: "beta"}, model.TagLimits{Download: new(int64(5))}, 20, 1)

	m, readErr := repo.Model(ctx, orgID, modelID)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !errors.Is(err, model.ErrTooManyTagLimits) || len(m.Tags) != 0 {
		t.Fatalf("SetTag = %v leaving tags %v, want %v and no tag", err, m.Tags, model.ErrTooManyTagLimits)
	}
}
