package postgres

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/model"
)

func acceptedBuild(t *testing.T, repo model.Repository, orgID, modelID string) (model.Version, model.Upload, model.Build) {
	t.Helper()
	ctx := context.Background()
	if _, err := repo.CreateProfile(ctx, orgID, modelID, model.Profile{Name: "edge", Runtime: "onnxruntime", Quantization: "fp32"}); err != nil && !errors.Is(err, model.ErrProfileExists) {
		t.Fatal(err)
	}
	v, archive := pendingVersion(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	if _, err := repo.StoreFile(ctx, v.ID, archive.Size, archive.Object); err != nil {
		t.Fatal(err)
	}
	if err := repo.RecordCheck(ctx, v.ID, model.Check{State: model.CheckAccepted}); err != nil {
		t.Fatal(err)
	}
	builds, err := repo.ListBuilds(ctx, orgID, modelID, v.ID)
	if err != nil || len(builds) != 1 {
		t.Fatalf("builds = %+v (%v), want one", builds, err)
	}
	return v, archive, builds[0]
}

func readyBuild(t *testing.T, repo model.Repository, orgID, modelID string) (model.Version, model.Upload, model.Build) {
	t.Helper()
	v, archive, b := acceptedBuild(t, repo, orgID, modelID)
	ready := readyOutcome()
	if err := repo.RecordBuild(context.Background(), orgID, b.ID, ready); err != nil {
		t.Fatal(err)
	}
	return v, archive, withOutcome(b, ready)
}

func readyOutcome() model.Build {
	return model.Build{State: model.BuildReady, Size: 7, SHA256: "build", Object: uuid.NewV7().String()}
}

func withOutcome(b, outcome model.Build) model.Build {
	b.State, b.Size, b.SHA256, b.Object = outcome.State, outcome.Size, outcome.SHA256, outcome.Object
	return b
}

func TestBuildOutcomeIsRecordedOnlyOnAPendingBuildOfItsOrganisation(t *testing.T) {
	ctx := context.Background()
	_, repo, orgID, modelID := modelSchema(t)
	v, _, pending := acceptedBuild(t, repo, orgID, modelID)
	ready := readyOutcome()

	other := repo.RecordBuild(ctx, uuid.NewV7().String(), pending.ID, model.Build{State: model.BuildFailed, FailureReason: "other organisation"})
	first := repo.RecordBuild(ctx, orgID, pending.ID, ready)
	second := repo.RecordBuild(ctx, orgID, pending.ID, model.Build{State: model.BuildFailed, FailureReason: "late"})

	if !errors.Is(other, model.ErrNotFound) || first != nil || !errors.Is(second, model.ErrNotFound) {
		t.Fatalf("record = %v, then %v then %v, want not found from another organisation, then nil then not found", other, first, second)
	}
	if _, _, err := repo.BuildToExport(ctx, orgID, pending.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("recorded build to export = %v, want not found", err)
	}
	want := withOutcome(pending, ready)
	if got, err := repo.ListBuilds(ctx, orgID, modelID, v.ID); err != nil || !reflect.DeepEqual(got, []model.Build{want}) {
		t.Fatalf("builds = %+v (%v), want %+v", got, err, want)
	}
}

func TestDeletingAVersionOrItsModelPurgesItsBuildFiles(t *testing.T) {
	tests := []struct {
		name   string
		delete func(repo model.Repository, orgID, modelID, versionID string) error
	}{
		{"version", func(repo model.Repository, orgID, _, versionID string) error {
			return repo.DeleteVersion(context.Background(), orgID, versionID)
		}},
		{"model", func(repo model.Repository, orgID, modelID, _ string) error {
			return repo.DeleteModel(context.Background(), orgID, modelID)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, repo, orgID, modelID := modelSchema(t)
			v, archive, b := readyBuild(t, repo, orgID, modelID)

			if err := tt.delete(repo, orgID, modelID, v.ID); err != nil {
				t.Fatal(err)
			}

			want := []model.Abandoned{
				{OrganisationID: orgID, VersionID: v.ID, File: model.FileArchive, Object: archive.Object},
				{OrganisationID: orgID, VersionID: v.ID, File: model.FileBuild, Object: b.Object},
			}
			if got := queuedPurges(t, db); !reflect.DeepEqual(got, want) {
				t.Fatalf("queued files = %+v, want %+v", got, want)
			}
		})
	}
}

func TestReadyBuildCountsInItsModelsStorage(t *testing.T) {
	_, repo, orgID, modelID := modelSchema(t)
	_, archive, b := readyBuild(t, repo, orgID, modelID)

	got, err := repo.KeyStorage(context.Background(), orgID, "project")

	if want := (model.KeyStorage{Key: "project", Values: []model.TagUsage{}, Untagged: archive.Size + b.Size}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("key storage = %+v (%v), want %+v", got, err, want)
	}
}
