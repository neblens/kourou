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

func (r subscriptions) Create(ctx context.Context, organisationID, url, secret string, max int) (subscription.Subscription, error) {
	var created subscription.Subscription
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := lockSubscriptions(ctx, tx, organisationID); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `INSERT INTO subscriptions (id, organisation_id, url, secret) SELECT $1, $2::uuid, $3, $4
			WHERE (SELECT count(*) FROM subscriptions WHERE organisation_id = $2::uuid) < $5
			RETURNING id::text, url, secret, created_at`, uuid.NewV7().String(), organisationID, url, secret, max)
		if err != nil {
			return fmt.Errorf("create subscription: %w", err)
		}
		created, err = one[subscription.Subscription](rows, subscription.ErrTooManySubscriptions)
		return err
	})
	return created, err
}

func lockSubscriptions(ctx context.Context, tx pgx.Tx, organisationID string) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended('subscriptions ' || $1, 0))", organisationID); err != nil {
		return fmt.Errorf("lock organisation subscriptions: %w", err)
	}
	return nil
}

func (r subscriptions) List(ctx context.Context, organisationID string) ([]subscription.Subscription, error) {
	rows, err := r.pool.Query(ctx, "SELECT id::text, url, '', created_at FROM subscriptions WHERE organisation_id = $1 ORDER BY created_at, id", organisationID)
	if err != nil {
		return nil, fmt.Errorf("list subscriptions: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[subscription.Subscription])
	if err != nil {
		return nil, fmt.Errorf("list subscriptions: %w", err)
	}
	return list, nil
}

func (r subscriptions) Delete(ctx context.Context, organisationID, id string) error {
	deleted, err := r.pool.Exec(ctx, "DELETE FROM subscriptions WHERE organisation_id = $1 AND id = $2", organisationID, id)
	if err != nil {
		return fmt.Errorf("delete subscription: %w", err)
	}
	if deleted.RowsAffected() == 0 {
		return subscription.ErrNotFound
	}
	return nil
}

func (r subscriptions) Get(ctx context.Context, organisationID, id string) (subscription.Subscription, error) {
	rows, err := r.pool.Query(ctx, "SELECT id::text, url, secret, created_at FROM subscriptions WHERE organisation_id = $1 AND id = $2", organisationID, id)
	if err != nil {
		return subscription.Subscription{}, fmt.Errorf("find subscription: %w", err)
	}
	return one[subscription.Subscription](rows, subscription.ErrNotFound)
}
