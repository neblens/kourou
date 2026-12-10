package postgres

import (
	"context"
	"fmt"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/organisation"
)

const (
	organisationColumns = "id, name, created_at, max_file_size, storage_limit, download_limit, api.used_storage(id)"
	usageColumns        = "id, name, to_char($1::date, 'YYYY-MM'), api.downloaded_bytes(id, $1::date), download_limit"
)

type organisations struct {
	pool *pgxpool.Pool
}

func (r organisations) Create(ctx context.Context, name string) (organisation.Organisation, error) {
	rows, err := r.pool.Query(ctx, "INSERT INTO organisations (id, name) VALUES ($1, $2) RETURNING "+organisationColumns, uuid.NewV7().String(), name)
	if err != nil {
		return organisation.Organisation{}, fmt.Errorf("create organisation: %w", err)
	}
	return one[organisation.Organisation](rows, organisation.ErrNotFound)
}

func (r organisations) List(ctx context.Context) ([]organisation.Organisation, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+organisationColumns+" FROM organisations ORDER BY name, created_at")
	if err != nil {
		return nil, fmt.Errorf("list organisations: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[organisation.Organisation])
	if err != nil {
		return nil, fmt.Errorf("list organisations: %w", err)
	}
	return list, nil
}

func (r organisations) ByID(ctx context.Context, id string) (organisation.Organisation, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+organisationColumns+" FROM organisations WHERE id = $1", id)
	if err != nil {
		return organisation.Organisation{}, fmt.Errorf("find organisation %s: %w", id, err)
	}
	return one[organisation.Organisation](rows, organisation.ErrNotFound)
}

func (r organisations) Update(ctx context.Context, id string, p organisation.Patch) (organisation.Organisation, error) {
	rows, err := r.pool.Query(ctx, `UPDATE organisations SET
			max_file_size = CASE WHEN $2::boolean THEN $3::bigint ELSE max_file_size END,
			storage_limit = coalesce($4::bigint, storage_limit),
			download_limit = coalesce($5::bigint, download_limit)
		WHERE id = $1 RETURNING `+organisationColumns, id, p.SetsMaxFileSize, p.MaxFileSize, p.StorageLimit, p.DownloadLimit)
	if err != nil {
		return organisation.Organisation{}, fmt.Errorf("update organisation %s: %w", id, err)
	}
	return one[organisation.Organisation](rows, organisation.ErrNotFound)
}

func (r organisations) Usage(ctx context.Context, month time.Time) ([]organisation.Usage, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+usageColumns+" FROM organisations ORDER BY name, created_at", month)
	if err != nil {
		return nil, fmt.Errorf("list usage: %w", err)
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[organisation.Usage])
	if err != nil {
		return nil, fmt.Errorf("list usage: %w", err)
	}
	return list, nil
}

func (r organisations) UsageByID(ctx context.Context, id string, month time.Time) (organisation.Usage, error) {
	rows, err := r.pool.Query(ctx, "SELECT "+usageColumns+" FROM organisations WHERE id = $2", month, id)
	if err != nil {
		return organisation.Usage{}, fmt.Errorf("read usage of organisation %s: %w", id, err)
	}
	return one[organisation.Usage](rows, organisation.ErrNotFound)
}
