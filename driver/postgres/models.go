package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/domain/model"
)

const (
	versionColumns = "v.id, v.name, coalesce(v.config_size, 0), v.config_sha256, coalesce(v.weights_size, 0), v.weights_sha256, v.created_at, coalesce(v.config_object::text, ''), coalesce(v.weights_object::text, '')"
	versionStored  = "v.config_size IS NOT NULL AND v.weights_size IS NOT NULL"
)

var storeFile = map[string]string{
	model.FileConfig:  "UPDATE versions AS v SET config_size = $2, config_object = $3 WHERE v.id = $1 AND v.config_size IS NULL RETURNING " + versionColumns,
	model.FileWeights: "UPDATE versions AS v SET weights_size = $2, weights_object = $3 WHERE v.id = $1 AND v.weights_size IS NULL RETURNING " + versionColumns,
}

type models struct {
	pool *pgxpool.Pool
}

func (r models) CreateModel(ctx context.Context, organisationID, name string) (model.Model, error) {
	m := model.Model{Name: name}
	err := r.pool.QueryRow(ctx, "INSERT INTO models (organisation_id, name) VALUES ($1, $2) RETURNING id, created_at", organisationID, name).Scan(&m.ID, &m.CreatedAt)
	if err != nil {
		return model.Model{}, fmt.Errorf("create model: %w", err)
	}
	return m, nil
}

func (r models) ListModels(ctx context.Context, organisationID string) ([]model.Model, error) {
	rows, err := r.pool.Query(ctx, "SELECT id, name, created_at FROM models WHERE organisation_id = $1 ORDER BY name, created_at", organisationID)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.Model])
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	return list, nil
}

func (r models) ListVersions(ctx context.Context, organisationID, modelID string) ([]model.Version, error) {
	var exists bool
	if err := r.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM models WHERE id = $1 AND organisation_id = $2)", modelID, organisationID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("find model: %w", err)
	}
	if !exists {
		return nil, model.ErrNotFound
	}
	rows, err := r.pool.Query(ctx, "SELECT "+versionColumns+" FROM versions v WHERE v.model_id = $1 AND "+versionStored+" ORDER BY v.created_at, v.name", modelID)
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	versions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.Version])
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	return versions, nil
}

func (r models) Version(ctx context.Context, organisationID, modelID, versionID string) (model.Version, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+versionColumns+` FROM versions v JOIN models m ON m.id = v.model_id
		WHERE m.organisation_id = $1 AND v.model_id = $2 AND v.id = $3 AND `+versionStored, organisationID, modelID, versionID)
	if err != nil {
		return model.Version{}, fmt.Errorf("find version: %w", err)
	}
	return one[model.Version](rows, model.ErrNotFound)
}

func (r models) CreateVersion(ctx context.Context, organisationID, modelID string, v model.Version) (model.Version, error) {
	rows, err := r.pool.Query(ctx, `INSERT INTO versions AS v (model_id, name, config_sha256, weights_sha256)
		SELECT id, $3, $4, $5 FROM models WHERE id = $2 AND organisation_id = $1 RETURNING `+versionColumns,
		organisationID, modelID, v.Name, v.ConfigSHA256, v.WeightsSHA256)
	if err != nil {
		return model.Version{}, fmt.Errorf("insert version: %w", err)
	}
	return one[model.Version](rows, model.ErrNotFound)
}

func (r models) PendingVersion(ctx context.Context, modelID, versionID string) (model.PendingVersion, error) {
	rows, err := r.pool.Query(ctx, "SELECT m.organisation_id, "+versionColumns+` FROM versions v JOIN models m ON m.id = v.model_id
		WHERE v.model_id = $1 AND v.id = $2`, modelID, versionID)
	if err != nil {
		return model.PendingVersion{}, fmt.Errorf("find pending version: %w", err)
	}
	return one[model.PendingVersion](rows, model.ErrNotFound)
}

func (r models) StoreFile(ctx context.Context, versionID, file string, size int64, object string) (model.Version, error) {
	rows, err := r.pool.Query(ctx, storeFile[file], versionID, size, object)
	if err != nil {
		return model.Version{}, fmt.Errorf("store file: %w", err)
	}
	return one[model.Version](rows, model.ErrAlreadyStored)
}

func (r models) DeleteVersion(ctx context.Context, organisationID, versionID string) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM versions v USING models m
		WHERE m.id = v.model_id AND m.organisation_id = $1 AND v.id = $2`, organisationID, versionID)
	if err != nil {
		return fmt.Errorf("delete version: %w", err)
	}
	return nil
}

func one[T any](rows pgx.Rows, missing error) (T, error) {
	v, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[T])
	if errors.Is(err, pgx.ErrNoRows) {
		return v, missing
	}
	if err != nil {
		return v, fmt.Errorf("read row: %w", err)
	}
	return v, nil
}
