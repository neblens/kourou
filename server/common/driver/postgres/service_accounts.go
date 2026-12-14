package postgres

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

const serviceAccountColumns = "id, organization_id, name, created_at, withdrawn_at, CASE WHEN withdrawn_at IS NULL AND previous_key_expires_at > now() THEN previous_key_expires_at END"

type serviceAccounts struct {
	pool *pgxpool.Pool
}

func (r serviceAccounts) Register(ctx context.Context, organizationID, name string, keyHash []byte) (serviceaccount.ServiceAccount, error) {
	rows, err := r.pool.Query(ctx, "INSERT INTO service_accounts (id, organization_id, name, key_hash) VALUES ($1, $2, $3, $4) RETURNING "+serviceAccountColumns, uuid.NewV7().String(), organizationID, name, keyHash)
	if err != nil {
		return serviceaccount.ServiceAccount{}, fmt.Errorf("insert service account: %w", err)
	}
	s, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[serviceaccount.ServiceAccount])
	if err != nil {
		return serviceaccount.ServiceAccount{}, fmt.Errorf("insert service account: %w", err)
	}
	return s, nil
}

func (r serviceAccounts) List(ctx context.Context, organizationID, after string, limit int) ([]serviceaccount.ServiceAccount, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+serviceAccountColumns+" FROM service_accounts WHERE organization_id = $1 AND id > $2 ORDER BY id LIMIT $3", organizationID, startAfter(after, firstID), limit)
	if err != nil {
		return nil, fmt.Errorf("list service accounts: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[serviceaccount.ServiceAccount])
	if err != nil {
		return nil, fmt.Errorf("list service accounts: %w", err)
	}
	return list, nil
}

func (r serviceAccounts) Withdraw(ctx context.Context, organizationID, id string) error {
	tag, err := r.pool.Exec(ctx, "UPDATE service_accounts SET withdrawn_at = coalesce(withdrawn_at, now()) WHERE id = $1 AND organization_id = $2", id, organizationID)
	if err != nil {
		return fmt.Errorf("withdraw service account %s: %w", id, err)
	}
	if tag.RowsAffected() == 0 {
		return serviceaccount.ErrNotFound
	}
	return nil
}

func (r serviceAccounts) Rotate(ctx context.Context, organizationID, id string, keyHash []byte, graceSeconds int64) (serviceaccount.ServiceAccount, error) {
	rows, err := r.pool.Query(ctx, "UPDATE service_accounts SET previous_key_hash = key_hash, previous_key_expires_at = now() + $4 * interval '1 second', key_hash = $3 WHERE id = $1 AND organization_id = $2 AND withdrawn_at IS NULL RETURNING "+serviceAccountColumns, id, organizationID, keyHash, graceSeconds)
	if err != nil {
		return serviceaccount.ServiceAccount{}, fmt.Errorf("rotate service account %s: %w", id, err)
	}
	s, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[serviceaccount.ServiceAccount])
	if errors.Is(err, pgx.ErrNoRows) {
		return serviceaccount.ServiceAccount{}, serviceaccount.ErrNotFound
	}
	if err != nil {
		return serviceaccount.ServiceAccount{}, fmt.Errorf("rotate service account %s: %w", id, err)
	}
	return s, nil
}

func (r serviceAccounts) ActiveByKeyHash(ctx context.Context, keyHash []byte) (serviceaccount.Authenticated, error) {
	var s serviceaccount.Authenticated
	pairs := newRatePairs()
	err := r.pool.QueryRow(ctx, "SELECT id, organization_id, name, created_at, max_file_size, storage_limit, "+rateColumns+" FROM admin.authenticate($1)", keyHash).Scan(append([]any{&s.ID, &s.OrganizationID, &s.Name, &s.CreatedAt, &s.MaxFileSize, &s.StorageLimit}, pairs.targets()...)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return serviceaccount.Authenticated{}, serviceaccount.ErrNotFound
	}
	if err != nil {
		return serviceaccount.Authenticated{}, fmt.Errorf("authenticate service account: %w", err)
	}
	s.RateLimits = pairs.limits()
	return s, nil
}

func (r serviceAccounts) RateLimits(ctx context.Context, organizationID string) (map[string]organization.Rate, error) {
	pairs := newRatePairs()
	err := r.pool.QueryRow(ctx, "SELECT "+rateColumns+" FROM admin.organization_rate_limits($1)", organizationID).Scan(pairs.targets()...)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("read rate limits of organization %s: %w", organizationID, err)
	}
	return pairs.limits(), nil
}

func (r serviceAccounts) Active(ctx context.Context, serviceAccountID string) (bool, error) {
	var active bool
	if err := r.pool.QueryRow(ctx, "SELECT admin.service_account_active($1)", serviceAccountID).Scan(&active); err != nil {
		return false, fmt.Errorf("check service account: %w", err)
	}
	return active, nil
}
