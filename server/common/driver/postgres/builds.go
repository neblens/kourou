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
