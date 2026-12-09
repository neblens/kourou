package postgres

import (
	"context"
	"errors"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/model"
)

const (
	deadlockDetected  = "40P01"
	uniqueViolation   = "23505"
	maxDeleteAttempts = 3
	purgeBatchSize    = 100
	versionColumns    = "v.id, v.name, v.created_at"
	fileStored        = "f.size IS NOT NULL"
	fileUnfinished    = "f.cancelled_at IS NULL AND f.size IS NULL"
	fileCancelled     = "(f.cancelled_at IS NOT NULL OR (f.upload_expires_at <= now() AND f.size IS NULL))"
	versionFiles      = `SELECT organisation_id, version_id, object, storage_upload_id FROM (
			SELECT m.organisation_id, m.id AS model_id, v.id AS version_id, b.id AS file_id, coalesce(u.object, b.object)::text AS object, coalesce(u.storage_upload_id, '') AS storage_upload_id
			FROM builds b JOIN versions v ON v.id = b.version_id JOIN models m ON m.id = v.model_id
			LEFT JOIN uploads u ON u.id = b.id
			WHERE coalesce(u.object, b.object) IS NOT NULL
		) f WHERE `
	modelColumns     = "m.id, m.name, m.created_at, coalesce((SELECT jsonb_object_agg(t.key, t.value) FROM model_tags t WHERE t.model_id = m.id), '{}'), m.builds"
	usedStorage      = "SELECT api.used_storage($1)"
	modelUsedStorage = `coalesce((SELECT sum(s.used) FROM build_usage s JOIN versions v ON v.id = s.version_id WHERE v.model_id = m.id), 0)::bigint`
)

type models struct {
	pool *pgxpool.Pool
}

func (r models) CreateModel(ctx context.Context, organisationID, name, slug string, builds []model.DeclaredBuild) (model.Model, error) {
	m := model.Model{Name: name, Tags: map[string]string{}, Builds: builds}
	err := r.pool.QueryRow(ctx, "INSERT INTO models (id, organisation_id, name, slug, builds) VALUES ($1, $2, $3, $4, $5) RETURNING id, created_at", uuid.NewV7().String(), organisationID, name, slug, builds).Scan(&m.ID, &m.CreatedAt)
	if isUniqueViolation(err) {
		return model.Model{}, model.ErrModelNameTaken
	}
	if err != nil {
		return model.Model{}, fmt.Errorf("create model: %w", err)
	}
	return m, nil
}

func (r models) ListModels(ctx context.Context, organisationID string, tag model.Tag) ([]model.Model, error) {
	query := "SELECT " + modelColumns + " FROM models m"
	args := []any{organisationID}
	if tag != (model.Tag{}) {
		query += " JOIN model_tags f ON f.model_id = m.id AND f.key = $2 AND f.value = $3"
		args = append(args, tag.Key, tag.Value)
	}
	rows, err := r.pool.Query(ctx, query+" WHERE m.organisation_id = $1 ORDER BY m.name, m.created_at", args...)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.Model])
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	return list, nil
}

func (r models) Model(ctx context.Context, organisationID, modelID string) (model.Model, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+modelColumns+" FROM models m WHERE m.organisation_id = $1 AND m.id = $2", organisationID, modelID)
	if err != nil {
		return model.Model{}, fmt.Errorf("find model: %w", err)
	}
	return one[model.Model](rows, model.ErrNotFound)
}

func (r models) DeclaredBuilds(ctx context.Context, organisationID, modelID string) ([]model.DeclaredBuild, error) {
	var builds []model.DeclaredBuild
	err := r.pool.QueryRow(ctx, "SELECT builds FROM models WHERE organisation_id = $1 AND id = $2", organisationID, modelID).Scan(&builds)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find declared builds: %w", err)
	}
	return builds, nil
}

func (r models) ListVersions(ctx context.Context, organisationID, modelID string) ([]model.Version, error) {
	if err := r.modelExists(ctx, organisationID, modelID); err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, "SELECT "+versionColumns+" FROM versions v WHERE v.model_id = $1 ORDER BY v.created_at DESC, v.id DESC", modelID)
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	versions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.Version])
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	return versions, nil
}

func (r models) modelExists(ctx context.Context, organisationID, modelID string) error {
	var exists bool
	if err := r.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM models WHERE id = $1 AND organisation_id = $2)", modelID, organisationID).Scan(&exists); err != nil {
		return fmt.Errorf("find model: %w", err)
	}
	if !exists {
		return model.ErrNotFound
	}
	return nil
}

func (r models) Version(ctx context.Context, organisationID, modelID, versionID string) (model.VersionDetail, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+versionColumns+`, coalesce((SELECT jsonb_agg(jsonb_build_object('id', f.id, 'runtime', f.runtime, 'quantization', f.quantization, 'size', f.size, 'sha256', f.sha256, 'created_at', f.created_at) ORDER BY f.created_at, f.id)
		FROM builds f WHERE f.version_id = v.id AND `+fileStored+`), '[]')
		FROM versions v JOIN models m ON m.id = v.model_id
		WHERE m.organisation_id = $1 AND v.model_id = $2 AND v.id = $3`, organisationID, modelID, versionID)
	if err != nil {
		return model.VersionDetail{}, fmt.Errorf("find version: %w", err)
	}
	v, err := one[model.VersionDetail](rows, model.ErrNotFound)
	for i := range v.Builds {
		v.Builds[i].CreatedAt = v.Builds[i].CreatedAt.Local()
	}
	return v, err
}

func (r models) CreateVersion(ctx context.Context, organisationID, modelID string, v model.Version) (model.Version, error) {
	err := r.pool.QueryRow(ctx, `INSERT INTO versions (id, model_id, name)
		SELECT $3, id, $4 FROM models WHERE id = $2 AND organisation_id = $1 FOR KEY SHARE
		RETURNING created_at`, organisationID, modelID, v.ID, v.Name).Scan(&v.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.Version{}, model.ErrNotFound
	}
	if isUniqueViolation(err) {
		return model.Version{}, model.ErrVersionNameTaken
	}
	if err != nil {
		return model.Version{}, fmt.Errorf("insert version: %w", err)
	}
	return v, nil
}

func (r models) DeleteVersion(ctx context.Context, organisationID, modelID, versionID string) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		locked, err := tx.Exec(ctx, "SELECT 1 FROM versions v JOIN models m ON m.id = v.model_id WHERE m.organisation_id = $1 AND v.model_id = $2 AND v.id = $3 FOR UPDATE OF v", organisationID, modelID, versionID)
		if err != nil {
			return fmt.Errorf("lock version: %w", err)
		}
		if locked.RowsAffected() == 0 {
			return model.ErrNotFound
		}
		if _, err := tx.Exec(ctx, "SELECT 1 FROM builds WHERE version_id = $1 FOR UPDATE", versionID); err != nil {
			return fmt.Errorf("lock builds: %w", err)
		}
		if _, err := tx.Exec(ctx, "SELECT 1 FROM uploads u JOIN builds b ON b.id = u.id WHERE b.version_id = $1 FOR UPDATE OF u", versionID); err != nil {
			return fmt.Errorf("lock uploads: %w", err)
		}
		if err := enqueuePurges(ctx, tx, "organisation_id = $1 AND version_id = $2", organisationID, versionID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM versions WHERE id = $1", versionID); err != nil {
			return fmt.Errorf("delete version: %w", err)
		}
		return nil
	})
}

func (r models) DeleteModel(ctx context.Context, organisationID, modelID string) error {
	for attempt := 1; ; attempt++ {
		err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error { return deleteModel(ctx, tx, organisationID, modelID) })
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != deadlockDetected || attempt == maxDeleteAttempts {
			return err
		}
	}
}

func deleteModel(ctx context.Context, tx pgx.Tx, organisationID, modelID string) error {
	locked, err := tx.Exec(ctx, "SELECT 1 FROM models WHERE id = $1 AND organisation_id = $2 FOR UPDATE", modelID, organisationID)
	if err != nil {
		return fmt.Errorf("lock model: %w", err)
	}
	if locked.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM versions WHERE model_id = $1 FOR UPDATE", modelID); err != nil {
		return fmt.Errorf("lock versions: %w", err)
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM builds b JOIN versions v ON v.id = b.version_id WHERE v.model_id = $1 FOR UPDATE OF b", modelID); err != nil {
		return fmt.Errorf("lock builds: %w", err)
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM uploads u JOIN builds b ON b.id = u.id JOIN versions v ON v.id = b.version_id WHERE v.model_id = $1 FOR UPDATE OF u", modelID); err != nil {
		return fmt.Errorf("lock uploads: %w", err)
	}
	if err := enqueuePurges(ctx, tx, "model_id = $1", modelID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM versions WHERE model_id = $1", modelID); err != nil {
		return fmt.Errorf("delete versions: %w", err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM models WHERE id = $1", modelID); err != nil {
		return fmt.Errorf("delete model: %w", err)
	}
	return nil
}

func (r models) SetTag(ctx context.Context, organisationID, modelID string, t model.Tag, limit int) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		locked, err := tx.Exec(ctx, "SELECT 1 FROM models WHERE id = $1 AND organisation_id = $2 FOR NO KEY UPDATE", modelID, organisationID)
		if err != nil {
			return fmt.Errorf("lock model: %w", err)
		}
		if locked.RowsAffected() == 0 {
			return model.ErrNotFound
		}
		set, err := tx.Exec(ctx, `INSERT INTO model_tags (model_id, key, value) SELECT $1::uuid, $2, $3
			WHERE (SELECT count(*) FROM model_tags WHERE model_id = $1::uuid AND key <> $2) < $4
			ON CONFLICT (model_id, key) DO UPDATE SET value = EXCLUDED.value`, modelID, t.Key, t.Value, limit)
		if err != nil {
			return fmt.Errorf("set tag: %w", err)
		}
		if set.RowsAffected() == 0 {
			return model.ErrTooManyTags
		}
		return nil
	})
}

func (r models) RemoveTag(ctx context.Context, organisationID, modelID, key string) error {
	var found bool
	err := r.pool.QueryRow(ctx, `WITH m AS (SELECT id FROM models WHERE id = $1 AND organisation_id = $2),
		removed AS (DELETE FROM model_tags t USING m WHERE t.model_id = m.id AND t.key = $3)
		SELECT EXISTS (SELECT 1 FROM m)`, modelID, organisationID, key).Scan(&found)
	if err != nil {
		return fmt.Errorf("remove tag: %w", err)
	}
	if !found {
		return model.ErrNotFound
	}
	return nil
}

func (r models) KeyStorage(ctx context.Context, organisationID, key string) (model.KeyStorage, error) {
	rows, err := r.pool.Query(ctx, `SELECT t.value, sum(s.used)::bigint
		FROM (SELECT m.id, `+modelUsedStorage+` AS used FROM models m WHERE m.organisation_id = $1) s
		LEFT JOIN model_tags t ON t.model_id = s.id AND t.key = $2
		GROUP BY t.value ORDER BY t.value`, organisationID, key)
	if err != nil {
		return model.KeyStorage{}, fmt.Errorf("sum storage by key: %w", err)
	}
	s := model.KeyStorage{Key: key, Values: []model.TagUsage{}}
	var value *string
	var used int64
	_, err = pgx.ForEachRow(rows, []any{&value, &used}, func() error {
		if value == nil {
			s.Untagged = used
		} else {
			s.Values = append(s.Values, model.TagUsage{Value: *value, UsedStorage: used})
		}
		return nil
	})
	if err != nil {
		return model.KeyStorage{}, fmt.Errorf("sum storage by key: %w", err)
	}
	return s, nil
}

func (r models) UsedStorage(ctx context.Context, organisationID string) (int64, error) {
	return sumUsedStorage(ctx, r.pool, organisationID)
}

func sumUsedStorage(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, organisationID string) (int64, error) {
	var used int64
	if err := db.QueryRow(ctx, usedStorage, organisationID).Scan(&used); err != nil {
		return 0, fmt.Errorf("sum used storage: %w", err)
	}
	return used, nil
}

func (r models) TaggedModels(ctx context.Context, organisationID string, t model.Tag) ([]model.ModelUsage, error) {
	rows, err := r.pool.Query(ctx, `SELECT m.id, m.name, `+modelUsedStorage+`
		FROM models m JOIN model_tags t ON t.model_id = m.id AND t.key = $2 AND t.value = $3
		WHERE m.organisation_id = $1 ORDER BY m.name, m.created_at`, organisationID, t.Key, t.Value)
	if err != nil {
		return nil, fmt.Errorf("list tagged models: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.ModelUsage])
	if err != nil {
		return nil, fmt.Errorf("list tagged models: %w", err)
	}
	return list, nil
}

func isUniqueViolation(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.Code == uniqueViolation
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
