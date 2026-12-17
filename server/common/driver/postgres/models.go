package postgres

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
)

const (
	deadlockDetected  = "40P01"
	uniqueViolation   = "23505"
	maxDeleteAttempts = 3
	firstID           = "00000000-0000-0000-0000-000000000000"
	lastID            = "ffffffff-ffff-ffff-ffff-ffffffffffff"
	purgeBatchSize    = 100
	versionColumns    = "v.id, v.name, v.created_at, v.protected"
	fileStored        = "f.size IS NOT NULL"
	fileUnfinished    = "f.canceled_at IS NULL AND f.size IS NULL"
	fileCanceled      = "(f.canceled_at IS NOT NULL OR (f.upload_expires_at <= now() AND f.size IS NULL))"
	versionFiles      = `SELECT organization_id, version_id, object, storage_upload_id FROM (
			SELECT m.organization_id, m.id AS model_id, v.id AS version_id, b.id AS file_id, coalesce(u.object, b.object)::text AS object, coalesce(u.storage_upload_id, '') AS storage_upload_id
			FROM builds b JOIN versions v ON v.id = b.version_id JOIN models m ON m.id = v.model_id
			LEFT JOIN uploads u ON u.id = b.id
			WHERE coalesce(u.object, b.object) IS NOT NULL
		) f WHERE `
	modelColumns     = "m.id, m.name, m.created_at, coalesce((SELECT jsonb_object_agg(t.key, t.value) FROM model_tags t WHERE t.model_id = m.id), '{}'), m.builds"
	usedStorage      = "SELECT api.used_storage($1)"
	modelUsedStorage = `coalesce((SELECT sum(s.used) FROM build_usage s JOIN versions v ON v.id = s.version_id WHERE v.model_id = m.id), 0)::bigint`
)

type models struct {
	pool   *pgxpool.Pool
	logger log.Logger
}

func (r models) CreateModel(ctx context.Context, organizationID, name, slug string, builds []model.DeclaredBuild) (model.Model, error) {
	m := model.Model{Name: name, Tags: map[string]string{}, Builds: builds}
	err := r.pool.QueryRow(ctx, "INSERT INTO models (id, organization_id, name, slug, builds) VALUES ($1, $2, $3, $4, $5) RETURNING id, created_at", uuid.NewV7().String(), organizationID, name, slug, builds).Scan(&m.ID, &m.CreatedAt)
	if isUniqueViolation(err) {
		return model.Model{}, model.ErrModelNameTaken
	}
	if err != nil {
		return model.Model{}, fmt.Errorf("create model: %w", err)
	}
	return m, nil
}

func (r models) ListModels(ctx context.Context, organizationID string, tag model.Tag, after string, limit int) ([]model.Model, error) {
	query := "SELECT " + modelColumns + " FROM models m"
	args := []any{organizationID, startAfter(after, firstID), limit}
	if tag != (model.Tag{}) {
		query += " JOIN model_tags f ON f.model_id = m.id AND f.key = $4 AND f.value = $5"
		args = append(args, tag.Key, tag.Value)
	}
	rows, err := r.pool.Query(ctx, query+" WHERE m.organization_id = $1 AND m.id > $2 ORDER BY m.id LIMIT $3", args...)
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.Model])
	if err != nil {
		return nil, fmt.Errorf("list models: %w", err)
	}
	return list, nil
}

func (r models) Model(ctx context.Context, organizationID, modelID string) (model.Model, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+modelColumns+" FROM models m WHERE m.organization_id = $1 AND m.id = $2", organizationID, modelID)
	if err != nil {
		return model.Model{}, fmt.Errorf("find model: %w", err)
	}
	return one[model.Model](rows, model.ErrNotFound)
}

func (r models) DeclaredBuilds(ctx context.Context, organizationID, modelID string) ([]model.DeclaredBuild, error) {
	var builds []model.DeclaredBuild
	err := r.pool.QueryRow(ctx, "SELECT builds FROM models WHERE organization_id = $1 AND id = $2", organizationID, modelID).Scan(&builds)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find declared builds: %w", err)
	}
	return builds, nil
}

func (r models) UpdateDeclaredBuilds(ctx context.Context, organizationID, modelID string, change func([]model.DeclaredBuild) ([]model.DeclaredBuild, error)) (model.Model, error) {
	var m model.Model
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var builds []model.DeclaredBuild
		err := tx.QueryRow(ctx, "SELECT builds FROM models WHERE id = $1 AND organization_id = $2 FOR NO KEY UPDATE", modelID, organizationID).Scan(&builds)
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock model: %w", err)
		}
		changed, err := change(builds)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "UPDATE models m SET builds = $2 WHERE m.id = $1 AND m.organization_id = $3 RETURNING "+modelColumns, modelID, changed, organizationID)
		if err != nil {
			return fmt.Errorf("update declared builds: %w", err)
		}
		m, err = one[model.Model](rows, model.ErrNotFound)
		return err
	})
	return m, err
}

func (r models) ListVersions(ctx context.Context, organizationID, modelID, after string, limit int) ([]model.Version, error) {
	if err := r.modelExists(ctx, organizationID, modelID); err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, "SELECT "+versionColumns+" FROM versions v WHERE v.model_id = $1 AND v.id < $2 ORDER BY v.id DESC LIMIT $3", modelID, startAfter(after, lastID), limit)
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	versions, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.Version])
	if err != nil {
		return nil, fmt.Errorf("list versions: %w", err)
	}
	return versions, nil
}

func (r models) modelExists(ctx context.Context, organizationID, modelID string) error {
	var exists bool
	if err := r.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM models WHERE id = $1 AND organization_id = $2)", modelID, organizationID).Scan(&exists); err != nil {
		return fmt.Errorf("find model: %w", err)
	}
	if !exists {
		return model.ErrNotFound
	}
	return nil
}

func (r models) Version(ctx context.Context, organizationID, modelID, versionID string) (model.VersionDetail, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+versionColumns+`, coalesce((SELECT jsonb_agg(jsonb_build_object('id', f.id, 'runtime', f.runtime, 'quantization', f.quantization, 'size', f.size, 'sha256', f.sha256, 'created_at', f.created_at) ORDER BY f.created_at, f.id)
		FROM builds f WHERE f.version_id = v.id AND `+fileStored+`), '[]')
		FROM versions v JOIN models m ON m.id = v.model_id
		WHERE m.organization_id = $1 AND v.model_id = $2 AND v.id = $3`, organizationID, modelID, versionID)
	if err != nil {
		return model.VersionDetail{}, fmt.Errorf("find version: %w", err)
	}
	v, err := one[model.VersionDetail](rows, model.ErrNotFound)
	for i := range v.Builds {
		v.Builds[i].CreatedAt = v.Builds[i].CreatedAt.Local()
	}
	return v, err
}

func (r models) CreateVersion(ctx context.Context, organizationID, modelID string, v model.Version) (model.Version, error) {
	err := r.pool.QueryRow(ctx, `INSERT INTO versions (id, model_id, name)
		SELECT $3, id, $4 FROM models WHERE id = $2 AND organization_id = $1 FOR KEY SHARE
		RETURNING created_at`, organizationID, modelID, v.ID, v.Name).Scan(&v.CreatedAt)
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

func (r models) DeleteVersion(ctx context.Context, organizationID, modelID, versionID string) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		protected, err := lockVersion(ctx, tx, organizationID, modelID, versionID, "FOR UPDATE OF v")
		if err != nil {
			return err
		}
		if protected {
			return model.ErrVersionProtected
		}
		if _, err := tx.Exec(ctx, "SELECT 1 FROM builds WHERE version_id = $1 FOR UPDATE", versionID); err != nil {
			return fmt.Errorf("lock builds: %w", err)
		}
		if _, err := tx.Exec(ctx, "SELECT 1 FROM uploads u JOIN builds b ON b.id = u.id WHERE b.version_id = $1 FOR UPDATE OF u", versionID); err != nil {
			return fmt.Errorf("lock uploads: %w", err)
		}
		if err := enqueuePurges(ctx, tx, "organization_id = $1 AND version_id = $2", organizationID, versionID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM versions WHERE id = $1", versionID); err != nil {
			return fmt.Errorf("delete version: %w", err)
		}
		return nil
	})
}

func (r models) DeleteModel(ctx context.Context, organizationID, modelID string) error {
	for attempt := 1; ; attempt++ {
		err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error { return deleteModel(ctx, tx, organizationID, modelID) })
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != deadlockDetected || attempt == maxDeleteAttempts {
			return err
		}
	}
}

func deleteModel(ctx context.Context, tx pgx.Tx, organizationID, modelID string) error {
	locked, err := tx.Exec(ctx, "SELECT 1 FROM models WHERE id = $1 AND organization_id = $2 FOR UPDATE", modelID, organizationID)
	if err != nil {
		return fmt.Errorf("lock model: %w", err)
	}
	if locked.RowsAffected() == 0 {
		return model.ErrNotFound
	}
	rows, err := tx.Query(ctx, "SELECT protected FROM versions WHERE model_id = $1 FOR UPDATE", modelID)
	if err != nil {
		return fmt.Errorf("lock versions: %w", err)
	}
	protected, err := pgx.CollectRows(rows, pgx.RowTo[bool])
	if err != nil {
		return fmt.Errorf("lock versions: %w", err)
	}
	if slices.Contains(protected, true) {
		return model.ErrVersionProtected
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

func (r models) SetTag(ctx context.Context, organizationID, modelID string, t model.Tag, limit int) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		locked, err := tx.Exec(ctx, "SELECT 1 FROM models WHERE id = $1 AND organization_id = $2 FOR NO KEY UPDATE", modelID, organizationID)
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

func (r models) RemoveTag(ctx context.Context, organizationID, modelID, key string) error {
	var found bool
	err := r.pool.QueryRow(ctx, `WITH m AS (SELECT id FROM models WHERE id = $1 AND organization_id = $2),
		removed AS (DELETE FROM model_tags t USING m WHERE t.model_id = m.id AND t.key = $3)
		SELECT EXISTS (SELECT 1 FROM m)`, modelID, organizationID, key).Scan(&found)
	if err != nil {
		return fmt.Errorf("remove tag: %w", err)
	}
	if !found {
		return model.ErrNotFound
	}
	return nil
}

func (r models) KeyStorage(ctx context.Context, organizationID, key string) (model.KeyStorage, error) {
	rows, err := r.pool.Query(ctx, `WITH usage AS (SELECT t.value, sum(s.used)::bigint AS used
			FROM (SELECT m.id, `+modelUsedStorage+` AS used FROM models m WHERE m.organization_id = $1) s
			LEFT JOIN model_tags t ON t.model_id = s.id AND t.key = $2
			GROUP BY t.value),
		limits AS (SELECT value, storage_limit FROM tag_limits WHERE organization_id = $1 AND key = $2)
		SELECT coalesce(u.value, l.value), coalesce(u.used, 0), coalesce(l.storage_limit, $3)
		FROM usage u FULL JOIN limits l ON l.value = u.value
		ORDER BY 1`, organizationID, key, organization.Unlimited)
	if err != nil {
		return model.KeyStorage{}, fmt.Errorf("sum storage by key: %w", err)
	}
	s := model.KeyStorage{Key: key, Values: []model.TagUsage{}}
	var value *string
	var used, limit int64
	_, err = pgx.ForEachRow(rows, []any{&value, &used, &limit}, func() error {
		if value == nil {
			s.Untagged = used
		} else {
			s.Values = append(s.Values, model.TagUsage{Value: *value, UsedStorage: used, StorageLimit: limit})
		}
		return nil
	})
	if err != nil {
		return model.KeyStorage{}, fmt.Errorf("sum storage by key: %w", err)
	}
	return s, nil
}

func (r models) UsedStorage(ctx context.Context, organizationID string) (int64, error) {
	return sumUsedStorage(ctx, r.pool, organizationID)
}

func sumUsedStorage(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, organizationID string) (int64, error) {
	var used int64
	if err := db.QueryRow(ctx, usedStorage, organizationID).Scan(&used); err != nil {
		return 0, fmt.Errorf("sum used storage: %w", err)
	}
	return used, nil
}

func (r models) TagStorage(ctx context.Context, organizationID string, t model.Tag) ([]model.ModelUsage, int64, error) {
	var list []model.ModelUsage
	limit := organization.Unlimited
	err := pgx.BeginTxFunc(ctx, r.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT m.id, m.name, `+modelUsedStorage+`
			FROM models m JOIN model_tags t ON t.model_id = m.id AND t.key = $2 AND t.value = $3
			WHERE m.organization_id = $1 ORDER BY m.name, m.created_at`, organizationID, t.Key, t.Value)
		if err != nil {
			return fmt.Errorf("list tagged models: %w", err)
		}
		if list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[model.ModelUsage]); err != nil {
			return fmt.Errorf("list tagged models: %w", err)
		}
		err = tx.QueryRow(ctx, "SELECT storage_limit FROM tag_limits WHERE organization_id = $1 AND key = $2 AND value = $3", organizationID, t.Key, t.Value).Scan(&limit)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("read tag limit: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return list, limit, nil
}

func (r models) SetTagLimit(ctx context.Context, organizationID string, t model.Tag, limit int64, maxLimits int) error {
	if limit == organization.Unlimited {
		if _, err := r.pool.Exec(ctx, "DELETE FROM tag_limits WHERE organization_id = $1 AND key = $2 AND value = $3", organizationID, t.Key, t.Value); err != nil {
			return fmt.Errorf("lift tag limit: %w", err)
		}
		return nil
	}
	set, err := r.pool.Exec(ctx, `INSERT INTO tag_limits (organization_id, key, value, storage_limit) SELECT $1::uuid, $2, $3, $4
		WHERE (SELECT count(*) FROM tag_limits WHERE organization_id = $1::uuid AND (key, value) <> ($2, $3)) < $5
		ON CONFLICT (organization_id, key, value) DO UPDATE SET storage_limit = EXCLUDED.storage_limit`, organizationID, t.Key, t.Value, limit, maxLimits)
	if err != nil {
		return fmt.Errorf("set tag limit: %w", err)
	}
	if set.RowsAffected() == 0 {
		return model.ErrTooManyTagLimits
	}
	return nil
}

func startAfter(after, start string) string {
	if after == "" {
		return start
	}
	return after
}

func isUniqueViolation(err error) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.Code == uniqueViolation
}

func one[T any](rows pgx.Rows, missing error) (T, error) {
	return oneBy(rows, pgx.RowToStructByPos[T], missing)
}

func oneBy[T any](rows pgx.Rows, scan pgx.RowToFunc[T], missing error) (T, error) {
	v, err := pgx.CollectExactlyOneRow(rows, scan)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, missing
	}
	if err != nil {
		return v, fmt.Errorf("read row: %w", err)
	}
	return v, nil
}
