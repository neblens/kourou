package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/neblens/kourou/domain/job"
	"github.com/neblens/kourou/domain/model"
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
