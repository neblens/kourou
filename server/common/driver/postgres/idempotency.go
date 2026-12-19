package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/model"
)

func insertIdempotencyKey(ctx context.Context, tx pgx.Tx, organizationID string, key model.Idempotency, f model.FileRef) error {
	if key.Key == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO idempotency_keys (organization_id, key, request, model_id, version_id, build_id)
		VALUES ($1, $2, $3, $4, nullif($5, '')::uuid, nullif($6, '')::uuid)`, organizationID, key.Key, key.Request, f.ModelID, f.VersionID, f.BuildID)
	if isUniqueViolation(err) {
		return model.ErrIdempotencyKeyReused
	}
	if err != nil {
		return fmt.Errorf("insert idempotency key: %w", err)
	}
	return nil
}

func (r models) IdempotentCreation(ctx context.Context, organizationID, key string) (string, model.FileRef, error) {
	var request string
	var f model.FileRef
	err := r.pool.QueryRow(ctx, "SELECT request, model_id::text, coalesce(version_id::text, ''), coalesce(build_id::text, '') FROM idempotency_keys WHERE organization_id = $1 AND key = $2",
		organizationID, key).Scan(&request, &f.ModelID, &f.VersionID, &f.BuildID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", model.FileRef{}, model.ErrNotFound
	}
	if err != nil {
		return "", model.FileRef{}, fmt.Errorf("find idempotency key: %w", err)
	}
	return request, f, nil
}
