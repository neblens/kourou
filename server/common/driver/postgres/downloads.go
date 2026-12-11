package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/model"
)

type Downloads struct {
	pool *pgxpool.Pool
}

func (db *DB) Downloads() Downloads { return Downloads{db.pool} }

func (r Downloads) Build(ctx context.Context, organizationID string, f model.FileRef) (model.Build, error) {
	rows, err := r.pool.Query(ctx, "SELECT id, runtime, quantization, size, sha256, created_at, coalesce(object, '') FROM api.download_file($1, $2, $3, $4)", organizationID, f.ModelID, f.VersionID, f.BuildID)
	if err != nil {
		return model.Build{}, fmt.Errorf("find build: %w", err)
	}
	return one[model.Build](rows, model.ErrNotFound)
}

func (r Downloads) DownloadUsage(ctx context.Context, organizationID string, month time.Time) (limit, downloaded int64, err error) {
	if err := r.pool.QueryRow(ctx, "SELECT admin.download_limit($1), api.downloaded_bytes($1, $2)", organizationID, month).Scan(&limit, &downloaded); err != nil {
		return 0, 0, fmt.Errorf("read download usage: %w", err)
	}
	return limit, downloaded, nil
}

func (r Downloads) AddDownloadedBytes(ctx context.Context, downloaded map[model.MonthlyDownload]int64) error {
	var organizations []string
	var months []time.Time
	var bytes []int64
	for d, n := range downloaded {
		organizations = append(organizations, d.OrganizationID)
		months = append(months, d.Month)
		bytes = append(bytes, n)
	}
	_, err := r.pool.Exec(ctx, "SELECT api.add_downloaded_bytes(o, m, b) FROM unnest($1::uuid[], $2::date[], $3::bigint[]) AS t(o, m, b)", organizations, months, bytes)
	if err == nil {
		return nil
	}
	if _, refused := errors.AsType[*pgconn.PgError](err); refused || pgconn.SafeToRetry(err) {
		return fmt.Errorf("add downloaded bytes: %w: %w", model.ErrNotWritten, err)
	}
	return fmt.Errorf("add downloaded bytes: %w", err)
}
