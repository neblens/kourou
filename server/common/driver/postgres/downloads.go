package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/model"
)

type Downloads struct {
	pool *pgxpool.Pool
}

func (db *DB) Downloads() Downloads { return Downloads{db.pool} }

func (r Downloads) TaggedBuild(ctx context.Context, organizationID string, f model.FileRef) (model.TaggedBuild, error) {
	rows, err := r.pool.Query(ctx, "SELECT id, runtime, quantization, size, sha256, created_at, location, coalesce(object, ''), coalesce(data_key, ''), tags FROM api.download_file($1, $2, $3, $4)", organizationID, f.ModelID, f.VersionID, f.BuildID)
	if err != nil {
		return model.TaggedBuild{}, fmt.Errorf("find build: %w", err)
	}
	return one[model.TaggedBuild](rows, model.ErrNotFound)
}

func (r Downloads) DownloadUsage(ctx context.Context, organizationID string, month time.Time, tags map[string]string) ([]model.DownloadUsage, error) {
	query := "SELECT '', '', admin.download_limit($1), api.downloaded_bytes($1, $2)"
	args := []any{organizationID, month}
	if len(tags) > 0 {
		query += " UNION ALL SELECT * FROM api.tag_download_limits($1, $2, $3::jsonb) ORDER BY 1"
		args = append(args, tags)
	}
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("read download usage: %w", err)
	}
	usage, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.DownloadUsage, error) {
		var u model.DownloadUsage
		err := row.Scan(&u.Tag.Key, &u.Tag.Value, &u.Limit, &u.Downloaded)
		return u, err
	})
	if err != nil {
		return nil, fmt.Errorf("read download usage: %w", err)
	}
	return usage, nil
}

func (r Downloads) AddDownloadedBytes(ctx context.Context, downloaded map[model.MonthlyDownload]int64) error {
	var organizations, keys, values []string
	var months []time.Time
	var bytes []int64
	for d, n := range downloaded {
		organizations = append(organizations, d.OrganizationID)
		keys = append(keys, d.Key)
		values = append(values, d.Value)
		months = append(months, d.Month)
		bytes = append(bytes, n)
	}
	const rows = " FROM unnest($1::uuid[], $2::text[], $3::text[], $4::date[], $5::bigint[]) AS t(o, k, v, m, b) WHERE k "
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT api.add_downloaded_bytes(o, m, b)"+rows+"= ''", organizations, keys, values, months, bytes); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "SELECT api.add_tag_downloaded_bytes(o, k, v, m, b)"+rows+"<> ''", organizations, keys, values, months, bytes)
		return err
	})
	if err == nil {
		return nil
	}
	if _, refused := errors.AsType[*pgconn.PgError](err); refused || pgconn.SafeToRetry(err) {
		return fmt.Errorf("add downloaded bytes: %w: %w", model.ErrNotWritten, err)
	}
	return fmt.Errorf("add downloaded bytes: %w", err)
}
