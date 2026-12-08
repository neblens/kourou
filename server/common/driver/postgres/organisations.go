package postgres

import (
	"context"
	"fmt"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/core/domain/organisation"
)

const organisationColumns = "id, name, created_at, max_archive_size"

type organisations struct {
	pool *pgxpool.Pool
}

func (r organisations) Create(ctx context.Context, name string) (organisation.Organisation, error) {
	o := organisation.Organisation{Name: name}
	err := r.pool.QueryRow(ctx, "INSERT INTO organisations (id, name) VALUES ($1, $2) RETURNING id, created_at", uuid.NewV7().String(), name).Scan(&o.ID, &o.CreatedAt)
	if err != nil {
		return organisation.Organisation{}, fmt.Errorf("create organisation: %w", err)
	}
	return o, nil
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

func (r organisations) SetCap(ctx context.Context, id string, maxArchiveSize *int64) (organisation.Organisation, error) {
	rows, err := r.pool.Query(ctx, "UPDATE organisations SET max_archive_size = $2 WHERE id = $1 RETURNING "+organisationColumns, id, maxArchiveSize)
	if err != nil {
		return organisation.Organisation{}, fmt.Errorf("set cap of organisation %s: %w", id, err)
	}
	return one[organisation.Organisation](rows, organisation.ErrNotFound)
}
