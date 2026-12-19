package postgres

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/subscription"
)

func pendingNotifications(t *testing.T, db *DB, subscriptionID string) int {
	t.Helper()
	var n int
	err := db.pool.QueryRow(context.Background(), "SELECT count(*) FROM jobs WHERE kind = $1 AND payload->>'subscription_id' = $2", subscription.KindNotifyUpload, subscriptionID).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSubscriptionAtItsCapOfPendingNotificationsGetsNoNewOneWhileTheOthersStillDo(t *testing.T) {
	db, repo, orgID, modelID := modelSchema(t)
	ctx := context.Background()
	full, err := db.Subscriptions().Create(ctx, orgID, "https://full.example", "secret", 10)
	if err != nil {
		t.Fatal(err)
	}
	other, err := db.Subscriptions().Create(ctx, orgID, "https://other.example", "secret", 10)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(subscription.Notification{SubscriptionID: full.ID})
	if err != nil {
		t.Fatal(err)
	}
	err = pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		for range subscription.MaxPendingNotifications {
			if err := enqueue(ctx, tx, job.Job{ID: uuid.NewV7().String(), OrganizationID: orgID, Kind: subscription.KindNotifyUpload, Payload: payload}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f, file := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))

	if _, err := repo.StoreBuild(ctx, f, file.Size, file.Object); err != nil {
		t.Fatal(err)
	}

	if got, want := pendingNotifications(t, db, full.ID), subscription.MaxPendingNotifications; got != want {
		t.Fatalf("pending notifications of the full subscription = %d, want %d", got, want)
	}
	if got := pendingNotifications(t, db, other.ID); got != 1 {
		t.Fatalf("pending notifications of the other subscription = %d, want 1", got)
	}
}

func TestBuildStoredInAModelOfManyVersionsNotifiesTheNewestVersionsAndTheFullUsedStorage(t *testing.T) {
	db, repo, orgID, modelID := modelSchema(t)
	ctx := context.Background()
	var oldest string
	if err := db.pool.QueryRow(ctx, "INSERT INTO versions (id, model_id, name) VALUES (uuidv7(interval '-1 hour'), $1, 'oldest') RETURNING id::text", modelID).Scan(&oldest); err != nil {
		t.Fatal(err)
	}
	held := model.FileRef{ModelID: modelID, VersionID: oldest, BuildID: uuid.NewV7().String()}
	if err := repo.CreateBuild(ctx, orgID, held, model.Build{ID: held.BuildID, Runtime: "onnxruntime", Quantization: "fp32", SHA256: "build"}, time.Now().Add(time.Hour), model.Upload{Size: 7, Object: uuid.NewV7().String(), StorageUploadID: "storage-upload"}, organization.Unlimited, model.Idempotency{}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "INSERT INTO versions (id, model_id, name) SELECT uuidv7(interval '-1 minute'), $1, 'v' || n FROM generate_series(1, $2::int) n", modelID, subscription.MaxEventVersions); err != nil {
		t.Fatal(err)
	}
	f, file := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	if _, err := db.Subscriptions().Create(ctx, orgID, "https://hook.example", "secret", 10); err != nil {
		t.Fatal(err)
	}

	if _, err := repo.StoreBuild(ctx, f, file.Size, file.Object); err != nil {
		t.Fatal(err)
	}

	j, ok := claim(t, db.Jobs(), subscription.KindNotifyUpload, time.Minute)
	var notification subscription.Notification
	var event subscription.Event
	if !ok || json.Unmarshal(j.Payload, &notification) != nil || json.Unmarshal(notification.Event, &event) != nil {
		t.Fatalf("notification = %s, want one event", j.Payload)
	}
	versions := event.Storage.Versions
	if len(versions) != subscription.MaxEventVersions || versions[0].ID != f.VersionID || slices.ContainsFunc(versions, func(v subscription.VersionUsage) bool { return v.ID == oldest }) {
		t.Fatalf("event versions = %+v, want the %d newest, starting with %s and without %s", versions, subscription.MaxEventVersions, f.VersionID, oldest)
	}
	if got, want := event.Storage.ModelUsedStorage, file.Size+7; got != want {
		t.Fatalf("model used storage = %d, want %d", got, want)
	}
}
