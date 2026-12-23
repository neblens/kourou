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
	"github.com/neblens/kourou/core/domain/subscription"
)

const (
	deadlockDetected    = "40P01"
	uniqueViolation     = "23505"
	foreignKeyViolation = "23503"
	maxDeleteAttempts   = 3
	firstID             = "00000000-0000-0000-0000-000000000000"
	lastID              = "ffffffff-ffff-ffff-ffff-ffffffffffff"
	purgeBatchSize      = 100
	versionColumns      = "v.id, v.name, v.created_at, v.protected, " + versionUsedStorage
	fileStored          = "f.size IS NOT NULL"
	fileUnfinished      = "f.canceled_at IS NULL AND f.size IS NULL"
	fileCanceled        = "(f.canceled_at IS NOT NULL OR (f.upload_expires_at <= now() AND f.size IS NULL))"
	versionFiles        = `SELECT organization_id, version_id, object, storage_upload_id, location FROM (
			SELECT m.organization_id, m.id AS model_id, v.id AS version_id, b.id AS file_id, coalesce(u.object, b.object)::text AS object, coalesce(u.storage_upload_id, '') AS storage_upload_id, b.location
			FROM builds b JOIN versions v ON v.id = b.version_id JOIN models m ON m.id = v.model_id
			LEFT JOIN uploads u ON u.id = b.id
			WHERE coalesce(u.object, b.object) IS NOT NULL
		) f WHERE `
	modelTags          = "coalesce((SELECT jsonb_object_agg(t.key, t.value) FROM model_tags t WHERE t.model_id = m.id), '{}')"
	modelColumns       = "m.id, m.name, m.created_at, " + modelTags + ", m.builds, " + modelUsedStorage
	usedStorage        = "SELECT api.used_storage($1)"
	modelUsedStorage   = `coalesce((SELECT sum(s.used) FROM build_usage s JOIN versions v ON v.id = s.version_id WHERE v.model_id = m.id), 0)::bigint`
	versionUsedStorage = "coalesce((SELECT sum(s.used) FROM build_usage s WHERE s.version_id = v.id), 0)::bigint"
)

type models struct {
	pool                           *pgxpool.Pool
	logger                         log.Logger
	defaultMaxPendingNotifications int
}

func (r models) CreateModel(ctx context.Context, organizationID, name, slug string, builds []model.DeclaredBuild, tags map[string]string, key model.Idempotency) (model.Model, error) {
	m := model.Model{Name: name, Tags: tags, Builds: builds}
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, "INSERT INTO models (id, organization_id, name, slug, builds) VALUES ($1, $2, $3, $4, $5) RETURNING id, created_at", uuid.NewV7().String(), organizationID, name, slug, builds).Scan(&m.ID, &m.CreatedAt)
		if isUniqueViolation(err) {
			return model.ErrModelNameTaken
		}
		if err != nil {
			return fmt.Errorf("create model: %w", err)
		}
		if err := insertTags(ctx, tx, m.ID, tags); err != nil {
			return err
		}
		return insertIdempotencyKey(ctx, tx, organizationID, key, model.FileRef{ModelID: m.ID})
	})
	if err != nil {
		return model.Model{}, err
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

func (r models) Model(ctx context.Context, organizationID, modelID string) (model.ModelDetail, error) {
	var d model.ModelDetail
	err := pgx.BeginTxFunc(ctx, r.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT "+modelColumns+" FROM models m WHERE m.organization_id = $1 AND m.id = $2", organizationID, modelID)
		if err != nil {
			return fmt.Errorf("find model: %w", err)
		}
		if d.Model, err = one[model.Model](rows, model.ErrNotFound); err != nil {
			return err
		}
		d.TagStorage, err = tagUsage(ctx, tx, organizationID, d.Tags)
		return err
	})
	return d, err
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
	rows, err := r.pool.Query(ctx, "SELECT "+versionColumns+`, coalesce((SELECT jsonb_agg(jsonb_build_object('id', f.id, 'runtime', f.runtime, 'quantization', f.quantization, 'size', f.size, 'sha256', f.sha256, 'created_at', f.created_at, 'location', f.location, 'encrypted', f.data_key IS NOT NULL) ORDER BY f.created_at, f.id)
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

func (r models) CreateVersion(ctx context.Context, organizationID, modelID string, v model.Version, key model.Idempotency) (model.Version, error) {
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `INSERT INTO versions (id, model_id, name)
			SELECT $3, id, $4 FROM models WHERE id = $2 AND organization_id = $1 FOR KEY SHARE
			RETURNING created_at`, organizationID, modelID, v.ID, v.Name).Scan(&v.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return model.ErrNotFound
		}
		if isUniqueViolation(err) {
			return model.ErrVersionNameTaken
		}
		if err != nil {
			return fmt.Errorf("insert version: %w", err)
		}
		return insertIdempotencyKey(ctx, tx, organizationID, key, model.FileRef{ModelID: modelID, VersionID: v.ID})
	})
	if err != nil {
		return model.Version{}, err
	}
	return v, nil
}

func (r models) DeleteVersion(ctx context.Context, organizationID, modelID, versionID string) error {
	return r.notifying(ctx, func(tx pgx.Tx) ([]notified, error) {
		protected, err := lockVersion(ctx, tx, organizationID, modelID, versionID, "FOR UPDATE OF v")
		if err != nil {
			return nil, err
		}
		if protected {
			return nil, model.ErrVersionProtected
		}
		if _, err := tx.Exec(ctx, "SELECT 1 FROM builds WHERE version_id = $1 FOR UPDATE", versionID); err != nil {
			return nil, fmt.Errorf("lock builds: %w", err)
		}
		if _, err := tx.Exec(ctx, "SELECT 1 FROM uploads u JOIN builds b ON b.id = u.id WHERE b.version_id = $1 FOR UPDATE OF u", versionID); err != nil {
			return nil, fmt.Errorf("lock uploads: %w", err)
		}
		if err := enqueuePurges(ctx, tx, "organization_id = $1 AND version_id = $2", organizationID, versionID); err != nil {
			return nil, err
		}
		e := subscription.Event{Type: subscription.TypeVersionDeleted, Model: subscription.Named{ID: modelID}, Version: subscription.Named{ID: versionID}}
		if err := tx.QueryRow(ctx, "DELETE FROM versions v USING models m WHERE v.id = $1 AND m.id = v.model_id RETURNING m.name, v.name", versionID).Scan(&e.Model.Name, &e.Version.Name); err != nil {
			return nil, fmt.Errorf("delete version: %w", err)
		}
		if err := recordTagStorage(ctx, tx, organizationID, modelID, nil); err != nil {
			return nil, err
		}
		return []notified{r.tryNotify(ctx, tx, organizationID, e, nil)}, nil
	})
}

func (r models) DeleteModel(ctx context.Context, organizationID, modelID string) error {
	for attempt := 1; ; attempt++ {
		err := r.notifying(ctx, func(tx pgx.Tx) ([]notified, error) {
			return r.deleteModel(ctx, tx, organizationID, modelID)
		})
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != deadlockDetected || attempt == maxDeleteAttempts {
			return err
		}
	}
}

func (r models) deleteModel(ctx context.Context, tx pgx.Tx, organizationID, modelID string) ([]notified, error) {
	e := subscription.Event{Type: subscription.TypeModelDeleted, Model: subscription.Named{ID: modelID}}
	var tags map[string]string
	err := tx.QueryRow(ctx, "SELECT m.name, "+modelTags+" FROM models m WHERE m.id = $1 AND m.organization_id = $2 FOR UPDATE OF m", modelID, organizationID).Scan(&e.Model.Name, &tags)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, model.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("lock model: %w", err)
	}
	rows, err := tx.Query(ctx, "SELECT protected FROM versions WHERE model_id = $1 FOR UPDATE", modelID)
	if err != nil {
		return nil, fmt.Errorf("lock versions: %w", err)
	}
	protected, err := pgx.CollectRows(rows, pgx.RowTo[bool])
	if err != nil {
		return nil, fmt.Errorf("lock versions: %w", err)
	}
	if slices.Contains(protected, true) {
		return nil, model.ErrVersionProtected
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM builds b JOIN versions v ON v.id = b.version_id WHERE v.model_id = $1 FOR UPDATE OF b", modelID); err != nil {
		return nil, fmt.Errorf("lock builds: %w", err)
	}
	if _, err := tx.Exec(ctx, "SELECT 1 FROM uploads u JOIN builds b ON b.id = u.id JOIN versions v ON v.id = b.version_id WHERE v.model_id = $1 FOR UPDATE OF u", modelID); err != nil {
		return nil, fmt.Errorf("lock uploads: %w", err)
	}
	if err := enqueuePurges(ctx, tx, "model_id = $1", modelID); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM versions WHERE model_id = $1", modelID); err != nil {
		return nil, fmt.Errorf("delete versions: %w", err)
	}
	if _, err := tx.Exec(ctx, "DELETE FROM models WHERE id = $1", modelID); err != nil {
		return nil, fmt.Errorf("delete model: %w", err)
	}
	if err := recordTagStorage(ctx, tx, organizationID, modelID, tags); err != nil {
		return nil, err
	}
	return []notified{r.tryNotify(ctx, tx, organizationID, e, tags)}, nil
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

func startAfter(after, start string) string {
	if after == "" {
		return start
	}
	return after
}

func (r models) StorageLocation(ctx context.Context, organizationID string) (model.StorageLocation, error) {
	return organizationLocation(ctx, r.pool, organizationID)
}

func organizationLocation(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, organizationID string) (model.StorageLocation, error) {
	rows, err := db.Query(ctx, "SELECT coalesce(name, $2), coalesce(region, '') FROM admin.organization_location($1)", organizationID, model.DefaultLocation)
	if err != nil {
		return model.StorageLocation{}, fmt.Errorf("find the location of organization %s: %w", organizationID, err)
	}
	return one[model.StorageLocation](rows, organization.ErrNotFound)
}

func isUniqueViolation(err error) bool {
	return violates(err, uniqueViolation)
}

func violates(err error, code string) bool {
	pgErr, ok := errors.AsType[*pgconn.PgError](err)
	return ok && pgErr.Code == code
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
