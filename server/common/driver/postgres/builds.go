package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/subscription"
)

const buildColumns = "f.id, f.runtime, f.quantization, coalesce(f.size, 0), f.sha256, f.created_at, f.location, f.data_key IS NOT NULL, coalesce(f.object::text, ''), coalesce(f.data_key, '')"

func (r models) CreateBuild(ctx context.Context, organizationID string, f model.FileRef, b model.Build, uploadExpiresAt time.Time, u model.Upload, storageLimit int64, key model.Idempotency) error {
	return r.notifying(ctx, func(tx pgx.Tx) ([]notified, error) {
		if _, err := tx.Exec(ctx, "SELECT 1 FROM models WHERE id = $1 AND organization_id = $2 FOR SHARE", f.ModelID, organizationID); err != nil {
			return nil, fmt.Errorf("lock model: %w", err)
		}
		if _, err := lockVersion(ctx, tx, organizationID, f.ModelID, f.VersionID, "FOR KEY SHARE OF v"); err != nil {
			return nil, err
		}
		notices, err := r.cancel(ctx, tx, subscription.ReasonExpired, "f.version_id = $1 AND f.runtime = $2 AND f.quantization = $3 AND f.upload_expires_at <= now()",
			f.VersionID, b.Runtime, b.Quantization)
		if err != nil {
			return nil, err
		}
		var unfinished string
		err = tx.QueryRow(ctx, "SELECT f.id::text FROM builds f WHERE f.version_id = $1 AND f.runtime = $2 AND f.quantization = $3 AND "+fileUnfinished,
			f.VersionID, b.Runtime, b.Quantization).Scan(&unfinished)
		if err == nil {
			return nil, &model.UnfinishedBuildError{BuildID: unfinished}
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return nil, fmt.Errorf("find unfinished build: %w", err)
		}
		if err := holdLocation(ctx, tx, organizationID, b.Location); err != nil {
			return nil, err
		}
		if err := reserveStorage(ctx, tx, organizationID, u.Size, storageLimit); err != nil {
			return nil, err
		}
		if err := reserveTagStorage(ctx, tx, organizationID, f.ModelID, u.Size); err != nil {
			return nil, err
		}
		_, err = tx.Exec(ctx, "INSERT INTO builds (id, version_id, runtime, quantization, sha256, upload_expires_at, data_key, location) VALUES ($1, $2, $3, $4, $5, $6, nullif($7, ''), $8)",
			f.BuildID, f.VersionID, b.Runtime, b.Quantization, b.SHA256, uploadExpiresAt, b.DataKey, b.Location)
		if isUniqueViolation(err) {
			return nil, model.ErrBuildExists
		}
		if err != nil {
			return nil, fmt.Errorf("insert build: %w", err)
		}
		if err := insertUpload(ctx, tx, f, u); err != nil {
			return nil, err
		}
		return notices, insertIdempotencyKey(ctx, tx, organizationID, key, f)
	})
}

func holdLocation(ctx context.Context, tx pgx.Tx, organizationID, location string) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock_shared("+organizationLocationKey+")", organizationID); err != nil {
		return fmt.Errorf("lock the location of organization %s: %w", organizationID, err)
	}
	current, err := organizationLocation(ctx, tx, organizationID)
	if err != nil {
		return err
	}
	if current.Name != location {
		return model.ErrLocationChanged
	}
	return nil
}

func reserveStorage(ctx context.Context, tx pgx.Tx, organizationID string, size, limit int64) error {
	if limit == organization.Unlimited {
		return nil
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", organizationID); err != nil {
		return fmt.Errorf("lock organization storage: %w", err)
	}
	used, err := sumUsedStorage(ctx, tx, organizationID)
	if err != nil {
		return err
	}
	return model.CheckStorage(limit, used, size)
}

func (r models) CheckTagLimits(ctx context.Context, organizationID, modelID string, size int64) error {
	return checkTagStorage(ctx, r.pool, organizationID, modelID, size, "")
}

func reserveTagStorage(ctx context.Context, tx pgx.Tx, organizationID, modelID string, size int64) error {
	return checkTagStorage(ctx, tx, organizationID, modelID, size, " FOR UPDATE OF l")
}

func checkTagStorage(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, organizationID, modelID string, size int64, lock string) error {
	rows, err := db.Query(ctx, `SELECT l.key, l.value, l.storage_limit FROM tag_limits l JOIN model_tags t ON t.key = l.key AND t.value = l.value
		WHERE l.organization_id = $1 AND t.model_id = $2 AND l.storage_limit <> -1 ORDER BY l.key, l.value`+lock, organizationID, modelID)
	if err != nil {
		return fmt.Errorf("read tag limits: %w", err)
	}
	var keys, values []string
	var limits []int64
	var key, value string
	var limit int64
	if _, err := pgx.ForEachRow(rows, []any{&key, &value, &limit}, func() error {
		keys, values, limits = append(keys, key), append(values, value), append(limits, limit)
		return nil
	}); err != nil {
		return fmt.Errorf("read tag limits: %w", err)
	}
	if len(keys) == 0 {
		return nil
	}
	rows, err = db.Query(ctx, `SELECT l.key, l.value, l.storage_limit, coalesce(sum(`+modelUsedStorage+`), 0)::bigint
		FROM unnest($2::text[], $3::text[], $4::bigint[]) WITH ORDINALITY AS l(key, value, storage_limit, n)
		LEFT JOIN (models m JOIN model_tags t ON t.model_id = m.id AND m.organization_id = $1) ON t.key = l.key AND t.value = l.value
		GROUP BY l.n, l.key, l.value, l.storage_limit ORDER BY l.n`, organizationID, keys, values, limits)
	if err != nil {
		return fmt.Errorf("sum tag storage: %w", err)
	}
	var tag model.Tag
	var used int64
	_, err = pgx.ForEachRow(rows, []any{&tag.Key, &tag.Value, &limit, &used}, func() error {
		return model.CheckTagStorage(tag, limit, used, size)
	})
	if err != nil && !errors.Is(err, model.ErrStorageLimit) {
		return fmt.Errorf("sum tag storage: %w", err)
	}
	return err
}

func (r models) Build(ctx context.Context, organizationID string, f model.FileRef) (model.Build, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+buildColumns+" FROM "+fileOwner+" WHERE m.organization_id = $4 AND "+fileStored, f.ModelID, f.VersionID, f.BuildID, organizationID)
	if err != nil {
		return model.Build{}, fmt.Errorf("find build: %w", err)
	}
	return one[model.Build](rows, model.ErrNotFound)
}

func (r models) DeleteBuild(ctx context.Context, organizationID string, f model.FileRef) error {
	return r.notifying(ctx, func(tx pgx.Tx) ([]notified, error) {
		protected, err := lockVersion(ctx, tx, organizationID, f.ModelID, f.VersionID, "FOR SHARE OF v")
		if err != nil {
			return nil, err
		}
		if err := lockStored(ctx, tx, organizationID, f); err != nil {
			return nil, err
		}
		if protected {
			return nil, model.ErrVersionProtected
		}
		if err := enqueuePurges(ctx, tx, "organization_id = $1 AND file_id = $2", organizationID, f.BuildID); err != nil {
			return nil, err
		}
		e := subscription.Event{Type: subscription.TypeBuildDeleted, Model: subscription.Named{ID: f.ModelID}, Version: subscription.Named{ID: f.VersionID}}
		b := &e.Build
		err = tx.QueryRow(ctx, `WITH f AS (DELETE FROM builds WHERE id = $1 RETURNING id, version_id, runtime, quantization, size, sha256)
			SELECT m.name, v.name, f.id::text, f.runtime, f.quantization, f.size, f.sha256 FROM f JOIN versions v ON v.id = f.version_id JOIN models m ON m.id = v.model_id`,
			f.BuildID).Scan(&e.Model.Name, &e.Version.Name, &b.ID, &b.Runtime, &b.Quantization, &b.Size, &b.SHA256)
		if err != nil {
			return nil, fmt.Errorf("delete build: %w", err)
		}
		if err := recordTagStorage(ctx, tx, organizationID, f.ModelID, nil); err != nil {
			return nil, err
		}
		return []notified{r.tryNotify(ctx, tx, organizationID, e, nil)}, nil
	})
}
