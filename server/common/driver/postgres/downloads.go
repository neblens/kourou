package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/neblens/kourou/core/domain/model"
)

func (r models) DownloadUsage(ctx context.Context, organisationID string, month time.Time) (limit, downloaded int64, err error) {
	if err := r.pool.QueryRow(ctx, "SELECT admin.download_limit($1), api.downloaded_bytes($1, $2)", organisationID, month).Scan(&limit, &downloaded); err != nil {
		return 0, 0, fmt.Errorf("read download usage: %w", err)
	}
	return limit, downloaded, nil
}

func (r models) AddDownloadedBytes(ctx context.Context, downloaded map[model.MonthlyDownload]int64) error {
	var organisations []string
	var months []time.Time
	var bytes []int64
	for d, n := range downloaded {
		organisations = append(organisations, d.OrganisationID)
		months = append(months, d.Month)
		bytes = append(bytes, n)
	}
	_, err := r.pool.Exec(ctx, `INSERT INTO download_usage (organisation_id, month, bytes)
		SELECT * FROM unnest($1::uuid[], $2::date[], $3::bigint[])
		ON CONFLICT (organisation_id, month) DO UPDATE SET bytes = download_usage.bytes + EXCLUDED.bytes`, organisations, months, bytes)
	if err == nil {
		return nil
	}
	if _, refused := errors.AsType[*pgconn.PgError](err); refused || pgconn.SafeToRetry(err) {
		return fmt.Errorf("add downloaded bytes: %w: %w", model.ErrNotWritten, err)
	}
	return fmt.Errorf("add downloaded bytes: %w", err)
}
