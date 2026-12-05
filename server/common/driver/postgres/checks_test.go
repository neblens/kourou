package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
)

func queuedChecks(t *testing.T, db *DB) []model.CheckRequest {
	t.Helper()
	var queued []model.CheckRequest
	for j, ok := claim(t, db.Jobs(), model.KindCheckModel, time.Minute); ok; j, ok = claim(t, db.Jobs(), model.KindCheckModel, time.Minute) {
		var c model.CheckRequest
		if err := json.Unmarshal(j.Payload, &c); err != nil {
			t.Fatal(err)
		}
		queued = append(queued, c)
	}
	return queued
}

func TestStoredArchiveQueuesExactlyOneCheckJob(t *testing.T) {
	ctx := context.Background()
	db, repo, orgID, modelID := modelSchema(t)
	v, archive := pendingVersion(t, repo, orgID, modelID, time.Now().Add(time.Hour))

	_, storeErr := repo.StoreFile(ctx, v.ID, archive.Size, archive.Object)
	_, againErr := repo.StoreFile(ctx, v.ID, archive.Size, archive.Object)

	if storeErr != nil || !errors.Is(againErr, model.ErrAlreadyStored) {
		t.Fatalf("store = %v, store again = %v, want nil then already stored", storeErr, againErr)
	}
	j, ok := claim(t, db.Jobs(), model.KindCheckModel, time.Minute)
	if want := (job.Job{ID: j.ID, OrganisationID: orgID, Kind: model.KindCheckModel, Payload: j.Payload, Attempts: 1}); !ok || !reflect.DeepEqual(j, want) {
		t.Fatalf("check job = %+v (%v), want %+v", j, ok, want)
	}
	var payload model.CheckRequest
	if err := json.Unmarshal(j.Payload, &payload); err != nil || payload != (model.CheckRequest{VersionID: v.ID}) {
		t.Fatalf("payload = %s (%v), want the version %s", j.Payload, err, v.ID)
	}
	if more := queuedChecks(t, db); len(more) != 0 {
		t.Fatalf("other check jobs = %+v, want none", more)
	}
}

func TestCheckVerdictIsFinal(t *testing.T) {
	ctx := context.Background()
	_, repo, orgID, modelID := modelSchema(t)
	v, archive := pendingVersion(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	if _, err := repo.StoreFile(ctx, v.ID, archive.Size, archive.Object); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.VersionToCheck(ctx, orgID, v.ID); err != nil {
		t.Fatalf("pending version to check = %v, want it found", err)
	}

	first := repo.RecordCheck(ctx, v.ID, model.Check{State: model.CheckAccepted})
	second := repo.RecordCheck(ctx, v.ID, model.Check{State: model.CheckRefused, Reason: "late"})

	if err := errors.Join(first, second); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.VersionToCheck(ctx, orgID, v.ID); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("checked version to check = %v, want not found", err)
	}
	if got, err := repo.Version(ctx, orgID, modelID, v.ID); err != nil || got.Check != (model.Check{State: model.CheckAccepted}) {
		t.Fatalf("check = %+v (%v), want the first verdict kept", got.Check, err)
	}
}

type queuedExport struct {
	OrganisationID string
	BuildID        string
}

func byBuildID(a, b queuedExport) int { return strings.Compare(a.BuildID, b.BuildID) }

func queuedExports(t *testing.T, db *DB) []queuedExport {
	t.Helper()
	var queued []queuedExport
	for j, ok := claim(t, db.Jobs(), model.KindExportModel, time.Minute); ok; j, ok = claim(t, db.Jobs(), model.KindExportModel, time.Minute) {
		var e model.ExportRequest
		if err := json.Unmarshal(j.Payload, &e); err != nil {
			t.Fatal(err)
		}
		queued = append(queued, queuedExport{j.OrganisationID, e.BuildID})
	}
	slices.SortFunc(queued, byBuildID)
	return queued
}

func TestAcceptedCheckQueuesExactlyOneExportJobPerProfile(t *testing.T) {
	ctx := context.Background()
	db, repo, orgID, modelID := modelSchema(t)
	for _, runtime := range []string{"onnxruntime", "litert"} {
		if _, err := repo.CreateProfile(ctx, orgID, modelID, model.Profile{Name: "edge", Runtime: runtime, Quantization: "int8"}); err != nil {
			t.Fatal(err)
		}
	}
	v, archive := pendingVersion(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	if _, err := repo.StoreFile(ctx, v.ID, archive.Size, archive.Object); err != nil {
		t.Fatal(err)
	}

	first := repo.RecordCheck(ctx, v.ID, model.Check{State: model.CheckAccepted})
	second := repo.RecordCheck(ctx, v.ID, model.Check{State: model.CheckAccepted})

	if err := errors.Join(first, second); err != nil {
		t.Fatal(err)
	}
	builds, err := repo.ListBuilds(ctx, orgID, modelID, v.ID)
	if err != nil || len(builds) != 2 {
		t.Fatalf("builds = %+v (%v), want one per profile", builds, err)
	}
	var want []queuedExport
	for _, b := range builds {
		want = append(want, queuedExport{orgID, b.ID})
	}
	slices.SortFunc(want, byBuildID)
	if got := queuedExports(t, db); !reflect.DeepEqual(got, want) {
		t.Fatalf("export jobs = %+v, want one per build in the version's organisation: %+v", got, want)
	}
}
