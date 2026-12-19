package postgres

import (
	"context"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/subscription"
)

type subscriptions struct {
	pool *pgxpool.Pool
}

func (r subscriptions) Create(ctx context.Context, organizationID, url, secret string, max int) (subscription.Subscription, error) {
	var created subscription.Subscription
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := lockSubscriptions(ctx, tx, organizationID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `INSERT INTO subscriptions (id, organization_id, url, secret) SELECT $1, $2::uuid, $3, $4
			WHERE (SELECT count(*) FROM subscriptions WHERE organization_id = $2::uuid) < $5
			RETURNING id::text, url, secret, created_at`, uuid.NewV7().String(), organizationID, url, secret, max)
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
	rows, err := r.pool.Query(ctx, "SELECT id::text, url, '', created_at FROM subscriptions WHERE organization_id = $1 ORDER BY created_at, id", organizationID)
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

func (r subscriptions) Get(ctx context.Context, organizationID, id string) (subscription.Subscription, error) {
	rows, err := r.pool.Query(ctx, "SELECT id::text, url, secret, created_at FROM subscriptions WHERE organization_id = $1 AND id = $2", organizationID, id)
	if err != nil {
		return subscription.Subscription{}, fmt.Errorf("find subscription: %w", err)
	}
	return one[subscription.Subscription](rows, subscription.ErrNotFound)
}
