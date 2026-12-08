package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/neblens/kourou/core/domain/model"
)

const buildColumns = "f.id, f.runtime, f.quantization, coalesce(f.size, 0), f.sha256, f.created_at, coalesce(f.object::text, '')"

func (r models) CreateBuild(ctx context.Context, organisationID string, f model.FileRef, b model.Build, uploadExpiresAt time.Time, u model.Upload) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		_, err := cancel(ctx, tx, `UPDATE builds AS f SET cancelled_at = now() FROM versions v JOIN models m ON m.id = v.model_id
			WHERE v.id = f.version_id AND m.organisation_id = $1 AND m.id = $2 AND v.id = $3 AND f.runtime = $4 AND f.quantization = $5
			AND f.upload_expires_at <= now() AND `+fileUnfinished+` RETURNING f.id::text`,
			organisationID, f.ModelID, f.VersionID, b.Runtime, b.Quantization)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO builds (id, version_id, runtime, quantization, sha256, upload_expires_at)
			SELECT $4, v.id, $5, $6, $7, $8 FROM versions v JOIN models m ON m.id = v.model_id
			WHERE m.organisation_id = $1 AND m.id = $2 AND v.id = $3 AND v.size IS NOT NULL FOR KEY SHARE OF v`,
			organisationID, f.ModelID, f.VersionID, f.BuildID, b.Runtime, b.Quantization, b.SHA256, uploadExpiresAt)
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == uniqueViolation {
			return model.ErrBuildExists
		}
		if err != nil {
			return fmt.Errorf("insert build: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return model.ErrNotFound
		}
		return insertUpload(ctx, tx, f, u)
	})
}

func (r models) ListBuilds(ctx context.Context, organisationID, modelID, versionID string) ([]model.Build, error) {
	if _, err := r.Version(ctx, organisationID, modelID, versionID); err != nil {
		return nil, err
	}
	rows, err := r.pool.Query(ctx, "SELECT "+buildColumns+" FROM builds f WHERE f.version_id = $1 AND "+fileStored+" ORDER BY f.created_at, f.id", versionID)
	if err != nil {
		return nil, fmt.Errorf("list builds: %w", err)
	}
	builds, err := pgx.CollectRows(rows, pgx.RowToStructByPos[model.Build])
	if err != nil {
		return nil, fmt.Errorf("list builds: %w", err)
	}
	return builds, nil
}

func (r models) Build(ctx context.Context, organisationID string, f model.FileRef) (model.Build, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+buildColumns+" FROM "+fileOwner(f)+" WHERE m.organisation_id = $4 AND "+fileStored, f.ModelID, f.VersionID, f.ID(), organisationID)
	if err != nil {
		return model.Build{}, fmt.Errorf("find build: %w", err)
	}
	return one[model.Build](rows, model.ErrNotFound)
}

func (r models) StoreBuild(ctx context.Context, f model.FileRef, size int64, object string) (model.Build, error) {
	return store[model.Build](ctx, r, f, buildColumns, size, object)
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
