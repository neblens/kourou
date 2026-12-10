package postgres

import (
	"context"
	"encoding/json"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/job"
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
			if err := enqueue(ctx, tx, job.Job{ID: uuid.NewV7().String(), OrganisationID: orgID, Kind: subscription.KindNotifyUpload, Payload: payload}); err != nil {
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
