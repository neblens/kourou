package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/log/noop"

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
	s, err := subscriptionsOf(db).Create(context.Background(), orgID, "https://"+uuid.NewV7().String()+".example", "secret", "", 10)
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
	var ids []string
	err = pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) (err error) {
		ids, err = enqueue(ctx, tx, orgID, subscription.KindNotifyUpload, slices.Repeat([][]byte{payload}, n)...)
		return err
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

	if err := subscriptionsOf(db).Delete(ctx, orgID, s.ID); err != nil {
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
	if err := repo.CreateBuild(ctx, orgID, held, model.Build{ID: held.BuildID, Runtime: "onnxruntime", Quantization: "fp32", SHA256: "build", Location: model.DefaultLocation}, time.Now().Add(time.Hour), model.Upload{Size: 7, Object: uuid.NewV7().String(), StorageUploadID: "storage-upload"}, organization.Unlimited, model.Idempotency{}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "INSERT INTO versions (id, model_id, name) SELECT uuidv7(interval '-1 minute'), $1, 'v' || n FROM generate_series(1, $2::int) n", modelID, subscription.MaxEventVersions); err != nil {
		t.Fatal(err)
	}
	f, file := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	if _, err := repo.StoreBuild(ctx, f, file.Size, file.Object); err != nil {
		t.Fatal(err)
	}

	storage, err := subscriptionsOf(db).Storage(ctx, orgID, modelID, nil)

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
	go func() { deleted <- subscriptionsOf(db).Delete(ctx, orgID, s.ID) }()
	waitForALockWait(t, db)

	_, finished := worker.Exec(ctx, "DELETE FROM jobs WHERE id = $1", queued[0])
	if finished == nil {
		finished = worker.Commit(ctx)
	}

	if err := <-deleted; finished != nil || err != nil {
		t.Fatalf("finishing the notification = %v, deleting its subscription = %v, want both to succeed", finished, err)
	}
}

func subscriptionsOf(db *DB) subscription.Repository {
	return db.Subscriptions(organization.MinPendingNotifications)
}

type kept struct {
	ID        string
	CreatedAt time.Time
}

func keptNotifications(t *testing.T, db *DB, orgID string) []kept {
	t.Helper()
	rows, err := db.pool.Query(context.Background(), "SELECT id::text, created_at FROM notifications WHERE organization_id = $1 ORDER BY created_at, id", orgID)
	if err != nil {
		t.Fatal(err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[kept])
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func keepNotifications(t *testing.T, db *DB, orgID string, n int) []kept {
	t.Helper()
	_, err := db.pool.Exec(context.Background(), `INSERT INTO notifications (id, organization_id, created_at, event)
		SELECT k.id, $1, k.at, jsonb_build_object('id', k.id, 'created_at', k.at)
		FROM (SELECT uuidv7() AS id, now() - interval '1 hour' + i * interval '1 millisecond' AS at FROM generate_series(1, $2::int) i) k`, orgID, n)
	if err != nil {
		t.Fatal(err)
	}
	return keptNotifications(t, db, orgID)
}

func replayedEvents(t *testing.T, db *DB, subscriptionID string) []string {
	t.Helper()
	rows, err := db.pool.Query(context.Background(), "SELECT payload->'event'->>'id' FROM jobs WHERE subscription_id = $1 AND payload->'event'->>'id' IS NOT NULL ORDER BY run_after, id", subscriptionID)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func setReplayBatch(t *testing.T, db *DB, orgID string, batch int) {
	t.Helper()
	if _, err := db.Organizations().Update(context.Background(), orgID, organization.Patch{SetsMaxReplayNotifications: true, MaxReplayNotifications: &batch}); err != nil {
		t.Fatal(err)
	}
}

func TestAChangeIsKeptOnceForItsOrganizationWhateverItsSubscriptions(t *testing.T) {
	tests := []struct {
		name      string
		subscribe func(t *testing.T, db *DB, orgID string)
	}{
		{"no subscription", func(*testing.T, *DB, string) {}},
		{"two subscriptions", func(t *testing.T, db *DB, orgID string) {
			newSubscription(t, db, orgID)
			newSubscription(t, db, orgID)
		}},
		{"every subscription at its cap", func(t *testing.T, db *DB, orgID string) {
			queueNotifications(t, db, orgID, newSubscription(t, db, orgID).ID, organization.MinPendingNotifications)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, repo, orgID, modelID := modelSchema(t)
			tt.subscribe(t, db, orgID)

			storeBuilds(t, repo, orgID, modelID, 1)

			if got := len(keptNotifications(t, db, orgID)); got != 1 {
				t.Fatalf("kept notifications = %d, want 1", got)
			}
		})
	}
}

func TestReplayQueuesTheOldestKeptNotificationsUpToTheRoomUnderTheCapAndTheReplayBatch(t *testing.T) {
	tests := []struct {
		name    string
		cap     int
		batch   int
		pending int
		kept    int
		queued  int
	}{
		{"everything, with room to spare", 0, 0, 0, 2, 2},
		{"up to the room under the cap", 0, 0, 98, 3, 2},
		{"nothing at the cap", 0, 0, organization.MinPendingNotifications, 1, 0},
		{"up to the default batch of 1,000 under a higher cap", 2000, 0, 0, 1001, 1000},
		{"up to the batch under the room", 0, 5, 0, 6, 5},
		{"up to the room under a batch above the cap", 0, 500, 0, 101, 100},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, _, orgID, _ := modelSchema(t)
			if tt.cap != 0 {
				setPendingNotificationsCap(t, db, orgID, tt.cap)
			}
			if tt.batch != 0 {
				setReplayBatch(t, db, orgID, tt.batch)
			}
			s := newSubscription(t, db, orgID)
			queueNotifications(t, db, orgID, s.ID, tt.pending)
			kept := keepNotifications(t, db, orgID, tt.kept)

			got, err := subscriptionsOf(db).Replay(context.Background(), orgID, s.ID, time.Now().Add(-2*time.Hour))

			if err != nil {
				t.Fatal(err)
			}
			var resumeFrom time.Time
			if tt.queued < tt.kept {
				resumeFrom = kept[tt.queued].CreatedAt
			}
			if got.Queued != tt.queued || !got.ResumeFrom.Equal(resumeFrom) {
				t.Fatalf("replay = %+v, want %d queued and a resume from %v", got, tt.queued, resumeFrom)
			}
			want := make([]string, tt.queued)
			for i, k := range kept[:tt.queued] {
				want[i] = k.ID
			}
			if events := replayedEvents(t, db, s.ID); !slices.Equal(events, want) {
				t.Fatalf("queued events = %v, want the oldest %d in order", events, tt.queued)
			}
		})
	}
}

func TestReplayOfAnotherOrganizationsSubscriptionIsNotFound(t *testing.T) {
	db, _, orgID, _ := modelSchema(t)
	other, err := db.Organizations().Create(context.Background(), "other")
	if err != nil {
		t.Fatal(err)
	}
	s := newSubscription(t, db, other.ID)

	_, err = subscriptionsOf(db).Replay(context.Background(), orgID, s.ID, time.Now().Add(-time.Hour))

	if !errors.Is(err, subscription.ErrNotFound) {
		t.Fatalf("replay = %v, want not found", err)
	}
}

func TestDeletingASubscriptionKeepsTheOrganizationsKeptNotifications(t *testing.T) {
	db, repo, orgID, modelID := modelSchema(t)
	s := newSubscription(t, db, orgID)
	storeBuilds(t, repo, orgID, modelID, 1)

	if err := subscriptionsOf(db).Delete(context.Background(), orgID, s.ID); err != nil {
		t.Fatal(err)
	}

	if got := len(keptNotifications(t, db, orgID)); got != 1 {
		t.Fatalf("kept notifications = %d, want 1", got)
	}
}

func TestPurgeRemovesTheNotificationsKeptOver30DaysAndKeepsTheRest(t *testing.T) {
	db, _, orgID, _ := modelSchema(t)
	ctx := context.Background()
	kept := keepNotifications(t, db, orgID, 2)
	if _, err := db.pool.Exec(ctx, "UPDATE notifications SET created_at = now() - interval '31 days' WHERE id = $1", kept[0].ID); err != nil {
		t.Fatal(err)
	}

	if err := subscriptionsOf(db).Purge(ctx, time.Now().Add(-subscription.KeptFor)); err != nil {
		t.Fatal(err)
	}

	if got := keptNotifications(t, db, orgID); len(got) != 1 || got[0].ID != kept[1].ID {
		t.Fatalf("kept notifications = %v, want only %s", got, kept[1].ID)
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
