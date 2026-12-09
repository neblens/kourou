package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organisation"
)

const buildColumns = "f.id, f.runtime, f.quantization, coalesce(f.size, 0), f.sha256, f.created_at, coalesce(f.object::text, '')"

func (r models) CreateBuild(ctx context.Context, organisationID string, f model.FileRef, b model.Build, uploadExpiresAt time.Time, u model.Upload, storageLimit int64) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT 1 FROM models WHERE id = $1 AND organisation_id = $2 FOR SHARE", f.ModelID, organisationID); err != nil {
			return fmt.Errorf("lock model: %w", err)
		}
		locked, err := tx.Exec(ctx, "SELECT 1 FROM versions v JOIN models m ON m.id = v.model_id WHERE m.organisation_id = $1 AND m.id = $2 AND v.id = $3 FOR KEY SHARE OF v",
			organisationID, f.ModelID, f.VersionID)
		if err != nil {
			return fmt.Errorf("lock version: %w", err)
		}
		if locked.RowsAffected() == 0 {
			return model.ErrNotFound
		}
		_, err = cancel(ctx, tx, `UPDATE builds AS f SET cancelled_at = now()
			WHERE f.version_id = $1 AND f.runtime = $2 AND f.quantization = $3 AND f.upload_expires_at <= now() AND `+fileUnfinished+` RETURNING f.id::text`,
			f.VersionID, b.Runtime, b.Quantization)
		if err != nil {
			return err
		}
		var unfinished string
		err = tx.QueryRow(ctx, "SELECT f.id::text FROM builds f WHERE f.version_id = $1 AND f.runtime = $2 AND f.quantization = $3 AND "+fileUnfinished,
			f.VersionID, b.Runtime, b.Quantization).Scan(&unfinished)
		if err == nil {
			return &model.UnfinishedBuildError{BuildID: unfinished}
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("find unfinished build: %w", err)
		}
		if err := reserveStorage(ctx, tx, organisationID, u.Size, storageLimit); err != nil {
			return err
		}
		if err := reserveTagStorage(ctx, tx, organisationID, f.ModelID, u.Size); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO builds (id, version_id, runtime, quantization, sha256, upload_expires_at) VALUES ($1, $2, $3, $4, $5, $6)",
			f.BuildID, f.VersionID, b.Runtime, b.Quantization, b.SHA256, uploadExpiresAt)
		if isUniqueViolation(err) {
			return model.ErrBuildExists
		}
		if err != nil {
			return fmt.Errorf("insert build: %w", err)
		}
		return insertUpload(ctx, tx, f, u)
	})
}

func reserveStorage(ctx context.Context, tx pgx.Tx, organisationID string, size, limit int64) error {
	if limit == organisation.UnlimitedStorage {
		return nil
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", organisationID); err != nil {
		return fmt.Errorf("lock organisation storage: %w", err)
	}
	used, err := sumUsedStorage(ctx, tx, organisationID)
	if err != nil {
		return err
	}
	return model.CheckStorage(limit, used, size)
}

func (r models) CheckTagLimits(ctx context.Context, organisationID, modelID string, size int64) error {
	return checkTagStorage(ctx, r.pool, organisationID, modelID, size, "")
}

func reserveTagStorage(ctx context.Context, tx pgx.Tx, organisationID, modelID string, size int64) error {
	return checkTagStorage(ctx, tx, organisationID, modelID, size, " FOR UPDATE OF l")
}

func checkTagStorage(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, organisationID, modelID string, size int64, lock string) error {
	rows, err := db.Query(ctx, `SELECT l.key, l.value, l.storage_limit FROM tag_limits l JOIN model_tags t ON t.key = l.key AND t.value = l.value
		WHERE l.organisation_id = $1 AND t.model_id = $2 ORDER BY l.key, l.value`+lock, organisationID, modelID)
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
		LEFT JOIN (models m JOIN model_tags t ON t.model_id = m.id AND m.organisation_id = $1) ON t.key = l.key AND t.value = l.value
		GROUP BY l.n, l.key, l.value, l.storage_limit ORDER BY l.n`, organisationID, keys, values, limits)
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

func (r models) Build(ctx context.Context, organisationID string, f model.FileRef) (model.Build, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+buildColumns+" FROM "+fileOwner+" WHERE m.organisation_id = $4 AND "+fileStored, f.ModelID, f.VersionID, f.BuildID, organisationID)
	if err != nil {
		return model.Build{}, fmt.Errorf("find build: %w", err)
	}
	return one[model.Build](rows, model.ErrNotFound)
}

func (r models) DeleteBuild(ctx context.Context, organisationID string, f model.FileRef) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := lockStored(ctx, tx, organisationID, f); err != nil {
			return err
		}
		if err := enqueuePurges(ctx, tx, "organisation_id = $1 AND file_id = $2", organisationID, f.BuildID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM builds WHERE id = $1", f.BuildID); err != nil {
			return fmt.Errorf("delete build: %w", err)
		}
		return nil
	})
}
