package postgres

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/log/noop"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/subscription"
)

func pendingNotifications(t *testing.T, db *DB, subscriptionID string) int {
	t.Helper()
	var n int
	if err := db.pool.QueryRow(context.Background(), "SELECT count(*) FROM jobs WHERE subscription_id = $1", subscriptionID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func newSubscription(t *testing.T, db *DB, orgID string) subscription.Subscription {
	t.Helper()
	s, err := db.Subscriptions().Create(context.Background(), orgID, "https://"+uuid.NewV7().String()+".example", "secret", 10)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func queueNotifications(t *testing.T, db *DB, orgID, subscriptionID string, n int) []string {
	t.Helper()
	ctx := context.Background()
	payload, err := json.Marshal(subscription.Notification{SubscriptionID: subscriptionID})
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, n)
	err = pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		for i := range ids {
			ids[i] = uuid.NewV7().String()
			if err := enqueue(ctx, tx, job.Job{ID: ids[i], OrganizationID: orgID, Kind: subscription.KindNotifyUpload, Payload: payload}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func storeBuilds(t *testing.T, repo model.Repository, orgID, modelID string, n int) {
	t.Helper()
	for range n {
		f, file := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))
		if _, err := repo.StoreBuild(context.Background(), f, file.Size, file.Object); err != nil {
			t.Fatal(err)
		}
	}
}

func setPendingNotificationsCap(t *testing.T, db *DB, orgID string, maxPending int) {
	t.Helper()
	if _, err := db.Organizations().Update(context.Background(), orgID, organization.Patch{SetsMaxPendingNotifications: true, MaxPendingNotifications: &maxPending}); err != nil {
		t.Fatal(err)
	}
}

func TestSubscriptionOfAnOrganizationWithNoCapOfItsOwnQueuesUpToTheInstallDefaultThenSkips(t *testing.T) {
	db, _, orgID, modelID := modelSchema(t)
	repo := db.Models(noop.NewLoggerProvider(), 120)
	s := newSubscription(t, db, orgID)
	queueNotifications(t, db, orgID, s.ID, 119)

	storeBuilds(t, repo, orgID, modelID, 2)

	if got := pendingNotifications(t, db, s.ID); got != 120 {
		t.Fatalf("pending notifications = %d, want 120", got)
	}
}

func TestSubscriptionQueuesNotificationsUpToItsOrganizationCapThenSkipsWhileTheOthersStillQueue(t *testing.T) {
	db, repo, orgID, modelID := modelSchema(t)
	setPendingNotificationsCap(t, db, orgID, 150)
	full, other := newSubscription(t, db, orgID), newSubscription(t, db, orgID)
	queueNotifications(t, db, orgID, full.ID, 149)

	storeBuilds(t, repo, orgID, modelID, 2)

	if got := []int{pendingNotifications(t, db, full.ID), pendingNotifications(t, db, other.ID)}; !slices.Equal(got, []int{150, 2}) {
		t.Fatalf("pending notifications of the full and the other subscription = %v, want [150 2]", got)
	}
}

func TestAFinishedNotificationFreesItsPlaceForTheNextBuild(t *testing.T) {
	db, repo, orgID, modelID := modelSchema(t)
	s := newSubscription(t, db, orgID)
	queued := queueNotifications(t, db, orgID, s.ID, organization.MinPendingNotifications)
	if err := db.Jobs().Done(context.Background(), queued[0]); err != nil {
		t.Fatal(err)
	}

	storeBuilds(t, repo, orgID, modelID, 2)

	if got, want := pendingNotifications(t, db, s.ID), organization.MinPendingNotifications; got != want {
		t.Fatalf("pending notifications = %d, want %d", got, want)
	}
}

func TestLoweringTheCapUnderThePendingCountDeletesNoneAndSkipsTheNext(t *testing.T) {
	db, repo, orgID, modelID := modelSchema(t)
	setPendingNotificationsCap(t, db, orgID, 150)
	s := newSubscription(t, db, orgID)
	queueNotifications(t, db, orgID, s.ID, 120)

	setPendingNotificationsCap(t, db, orgID, organization.MinPendingNotifications)
	storeBuilds(t, repo, orgID, modelID, 1)

	if got := pendingNotifications(t, db, s.ID); got != 120 {
		t.Fatalf("pending notifications = %d, want 120", got)
	}
}

func TestDeletingASubscriptionDropsItsQueuedNotificationsAndTheirWorkersFinishWithoutError(t *testing.T) {
	db, _, orgID, _ := modelSchema(t)
	ctx := context.Background()
	s := newSubscription(t, db, orgID)
	queued := queueNotifications(t, db, orgID, s.ID, 3)

	if err := db.Subscriptions().Delete(ctx, orgID, s.ID); err != nil {
		t.Fatal(err)
	}
	finished := db.Jobs().Done(ctx, queued[0])

	if got := pendingNotifications(t, db, s.ID); got != 0 || finished != nil {
		t.Fatalf("pending notifications = %d, finishing a dropped one = %v, want 0 and no error", got, finished)
	}
}

func TestStorageOfAModelOfManyVersionsListsTheNewestVersionsAndTheFullUsedStorage(t *testing.T) {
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
	if _, err := repo.StoreBuild(ctx, f, file.Size, file.Object); err != nil {
		t.Fatal(err)
	}

	storage, err := db.Subscriptions().Storage(ctx, orgID, modelID, nil)

	if err != nil {
		t.Fatal(err)
	}
	versions := storage.Versions
	if len(versions) != subscription.MaxEventVersions || versions[0].ID != f.VersionID || slices.ContainsFunc(versions, func(v subscription.VersionUsage) bool { return v.ID == oldest }) {
		t.Fatalf("event versions = %+v, want the %d newest, starting with %s and without %s", versions, subscription.MaxEventVersions, f.VersionID, oldest)
	}
	if got, want := storage.ModelUsedStorage, file.Size+7; got != want {
		t.Fatalf("model used storage = %d, want %d", got, want)
	}
}

func TestDeletingASubscriptionWhileAWorkerFinishesOneOfItsNotificationsSucceedsForBoth(t *testing.T) {
	db, _, orgID, _ := modelSchema(t)
	ctx := context.Background()
	s := newSubscription(t, db, orgID)
	queued := queueNotifications(t, db, orgID, s.ID, 1)
	worker, err := db.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = worker.Rollback(ctx) }()
	if _, err := worker.Exec(ctx, "SELECT 1 FROM jobs WHERE id = $1 FOR UPDATE", queued[0]); err != nil {
		t.Fatal(err)
	}
	deleted := make(chan error, 1)
	go func() { deleted <- db.Subscriptions().Delete(ctx, orgID, s.ID) }()
	waitForALockWait(t, db)

	_, finished := worker.Exec(ctx, "DELETE FROM jobs WHERE id = $1", queued[0])
	if finished == nil {
		finished = worker.Commit(ctx)
	}

	if err := <-deleted; finished != nil || err != nil {
		t.Fatalf("finishing the notification = %v, deleting its subscription = %v, want both to succeed", finished, err)
	}
}

func waitForALockWait(t *testing.T, db *DB) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		var waiting bool
		if err := db.pool.QueryRow(context.Background(), "SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock')").Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
	}
	t.Fatal("the subscription delete never waited on the worker")
}
