package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/domain/organisation"
)

type organisations struct {
	pool *pgxpool.Pool
}

func (r organisations) Create(ctx context.Context, name string) (organisation.Organisation, error) {
	o := organisation.Organisation{Name: name}
	err := r.pool.QueryRow(ctx, "INSERT INTO organisations (name) VALUES ($1) RETURNING id, created_at", name).Scan(&o.ID, &o.CreatedAt)
	if err != nil {
		return organisation.Organisation{}, fmt.Errorf("create organisation: %w", err)
	}
	return o, nil
}

func (r organisations) List(ctx context.Context) ([]organisation.Organisation, error) {
	rows, err := r.pool.Query(ctx, "SELECT id, name, created_at FROM organisations ORDER BY name, created_at")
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
	o := organisation.Organisation{ID: id}
	err := r.pool.QueryRow(ctx, "SELECT name, created_at FROM organisations WHERE id = $1", id).Scan(&o.Name, &o.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return organisation.Organisation{}, organisation.ErrNotFound
	}
	if err != nil {
		return organisation.Organisation{}, fmt.Errorf("find organisation %s: %w", id, err)
	}
	return o, nil
}
