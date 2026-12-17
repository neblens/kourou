package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/model"
)

func (r models) SetVersionProtection(ctx context.Context, organizationID, modelID, versionID string, protected bool) (model.Version, error) {
	rows, err := r.pool.Query(ctx, "UPDATE versions v SET protected = $4 FROM models m WHERE m.id = v.model_id AND m.organization_id = $1 AND v.model_id = $2 AND v.id = $3 RETURNING "+versionColumns, organizationID, modelID, versionID, protected)
	if err != nil {
		return model.Version{}, fmt.Errorf("protect version: %w", err)
	}
	return one[model.Version](rows, model.ErrNotFound)
}

func lockVersion(ctx context.Context, tx pgx.Tx, organizationID, modelID, versionID, lock string) (bool, error) {
	rows, err := tx.Query(ctx, "SELECT v.protected FROM versions v JOIN models m ON m.id = v.model_id WHERE m.organization_id = $1 AND v.model_id = $2 AND v.id = $3 "+lock, organizationID, modelID, versionID)
	if err != nil {
		return false, fmt.Errorf("lock version: %w", err)
	}
	return oneBy(rows, pgx.RowTo[bool], model.ErrNotFound)
}
