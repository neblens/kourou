package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/subscription"
)

type subscriptions struct {
	pool                           *pgxpool.Pool
	defaultMaxPendingNotifications int
}

func (r subscriptions) Create(ctx context.Context, organizationID, url, secret, wrappedSecret string, max int) (subscription.Subscription, error) {
	var created subscription.Subscription
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := lockSubscriptions(ctx, tx, organizationID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `INSERT INTO subscriptions (id, organization_id, url, secret, wrapped_secret) SELECT $1, $2::uuid, $3, nullif($4, ''), nullif($5, '')
			WHERE (SELECT count(*) FROM subscriptions WHERE organization_id = $2::uuid) < $6
			RETURNING id::text, url, coalesce(secret, ''), coalesce(wrapped_secret, ''), created_at`, uuid.NewV7().String(), organizationID, url, secret, wrappedSecret, max)
		if err != nil {
			return fmt.Errorf("create subscription: %w", err)
		}
		created, err = one[subscription.Subscription](rows, subscription.ErrTooManySubscriptions)
		return err
	})
	return created, err
}

func lockSubscriptions(ctx context.Context, tx pgx.Tx, organizationID string) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('subscriptions ' || $1, 0))", organizationID); err != nil {
		return fmt.Errorf("lock organization subscriptions: %w", err)
	}
	return nil
}

func (r subscriptions) List(ctx context.Context, organizationID string) ([]subscription.Subscription, error) {
	rows, err := r.pool.Query(ctx, "SELECT id::text, url, '', '', created_at FROM subscriptions WHERE organization_id = $1 ORDER BY created_at, id", organizationID)
	if err != nil {
		return nil, fmt.Errorf("list subscriptions: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[subscription.Subscription])
	if err != nil {
		return nil, fmt.Errorf("list subscriptions: %w", err)
	}
	return list, nil
}

func (r subscriptions) Delete(ctx context.Context, organizationID, id string) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := lockSubscriptions(ctx, tx, organizationID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT 1 FROM jobs WHERE organization_id = $1 AND subscription_id = $2 FOR UPDATE", organizationID, id); err != nil {
			return fmt.Errorf("lock subscription notifications: %w", err)
		}
		deleted, err := tx.Exec(ctx, "DELETE FROM subscriptions WHERE organization_id = $1 AND id = $2", organizationID, id)
		if err != nil {
			return fmt.Errorf("delete subscription: %w", err)
		}
		if deleted.RowsAffected() == 0 {
			return subscription.ErrNotFound
		}
		return nil
	})
}

func (r subscriptions) Settings(ctx context.Context, organizationID string) (subscription.Settings, error) {
	var s subscription.Settings
	if err := r.pool.QueryRow(ctx, "SELECT api.notification_retries($1)", organizationID).Scan(&s.Retries); err != nil {
		return subscription.Settings{}, fmt.Errorf("read notification settings: %w", err)
	}
	return s, nil
}

func (r subscriptions) SetRetries(ctx context.Context, organizationID string, retries int) error {
	_, err := r.pool.Exec(ctx, `INSERT INTO notification_settings (organization_id, retries) VALUES ($1, $2)
		ON CONFLICT (organization_id) DO UPDATE SET retries = EXCLUDED.retries`, organizationID, retries)
	if err != nil {
		return fmt.Errorf("set notification retries: %w", err)
	}
	return nil
}

const (
	replayBatch = `SELECT least(greatest(coalesce(admin.max_pending_notifications($1), $3) - s.pending, 0), coalesce(admin.max_replay_notifications($1), $4)), api.notification_retries($1)
	FROM subscriptions s WHERE s.organization_id = $1 AND s.id = $2`
	replayKept = `SELECT created_at, event, deleted_tags FROM notifications
	WHERE organization_id = $1 AND created_at >= greatest($2::timestamptz, now() - $3::interval) ORDER BY created_at, id LIMIT $4::bigint + 1`
	purgeBatch = 10_000
)

type keptNotification struct {
	CreatedAt   time.Time
	Event       json.RawMessage
	DeletedTags map[string]string
}

func (r subscriptions) Replay(ctx context.Context, organizationID, id string, since time.Time) (subscription.Replayed, error) {
	var replayed subscription.Replayed
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := lockSubscriptions(ctx, tx, organizationID); err != nil {
			return err
		}
		var batch, retries int
		err := tx.QueryRow(ctx, replayBatch, organizationID, id, r.defaultMaxPendingNotifications, organization.DefaultReplayNotifications).Scan(&batch, &retries)
		if errors.Is(err, pgx.ErrNoRows) {
			return subscription.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read replay batch: %w", err)
		}
		rows, err := tx.Query(ctx, replayKept, organizationID, since, subscription.KeptFor, batch)
		if err != nil {
			return fmt.Errorf("read kept notifications: %w", err)
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[keptNotification])
		if err != nil {
			return fmt.Errorf("read kept notifications: %w", err)
		}
		if len(list) > batch {
			replayed.ResumeFrom, list = list[batch].CreatedAt.UTC(), list[:batch]
		}
		payloads := make([][]byte, len(list))
		for i, k := range list {
			if payloads[i], err = json.Marshal(subscription.Notification{SubscriptionID: id, Event: k.Event, DeletedTags: k.DeletedTags, Retries: retries}); err != nil {
				return fmt.Errorf("encode notification: %w", err)
			}
		}
		replayed.Queued = len(list)
		_, err = enqueue(ctx, tx, organizationID, subscription.KindNotifyUpload, payloads...)
		return err
	})
	return replayed, err
}

func (r subscriptions) Purge(ctx context.Context, before time.Time) error {
	for {
		purged, err := r.pool.Exec(ctx, "DELETE FROM notifications WHERE id IN (SELECT id FROM notifications WHERE created_at < $1 LIMIT $2)", before, purgeBatch)
		if err != nil {
			return fmt.Errorf("purge kept notifications: %w", err)
		}
		if purged.RowsAffected() < purgeBatch {
			return nil
		}
	}
}

func (r subscriptions) Get(ctx context.Context, organizationID, id string) (subscription.Subscription, error) {
	rows, err := r.pool.Query(ctx, "SELECT id::text, url, coalesce(secret, ''), coalesce(wrapped_secret, ''), created_at FROM subscriptions WHERE organization_id = $1 AND id = $2", organizationID, id)
	if err != nil {
		return subscription.Subscription{}, fmt.Errorf("find subscription: %w", err)
	}
	return one[subscription.Subscription](rows, subscription.ErrNotFound)
}

func (db *DB) PlaintextSecrets(ctx context.Context) ([]subscription.Subscription, error) {
	rows, err := db.pool.Query(ctx, "SELECT id::text, url, secret, '', created_at FROM subscriptions WHERE secret IS NOT NULL")
	if err != nil {
		return nil, fmt.Errorf("list plaintext subscription secrets: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[subscription.Subscription])
	if err != nil {
		return nil, fmt.Errorf("list plaintext subscription secrets: %w", err)
	}
	return list, nil
}

func (db *DB) WrapSecrets(ctx context.Context, plaintext []subscription.Subscription, wrap func(context.Context, []byte) (string, error)) error {
	for _, s := range plaintext {
		wrapped, err := wrap(ctx, []byte(s.Secret))
		if err != nil {
			return fmt.Errorf("subscription %s: %w", s.ID, err)
		}
		if _, err := db.pool.Exec(ctx, "UPDATE subscriptions SET wrapped_secret = $3, secret = NULL WHERE id = $1 AND secret = $2", s.ID, s.Secret, wrapped); err != nil {
			return fmt.Errorf("wrap subscription secret: %w", err)
		}
	}
	return nil
}
