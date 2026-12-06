package postgres

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func OpenTestSchema(ctx context.Context, url string) (db *DB, drop func() error, err error) {
	schema := "test_" + strings.ToLower(rand.Text())
	if err := execOn(ctx, url, "CREATE SCHEMA "+schema); err != nil {
		return nil, nil, fmt.Errorf("create test schema: %w", err)
	}
	dropSchema := func() error { return execOn(context.Background(), url, "DROP SCHEMA "+schema+" CASCADE") }
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, nil, errors.Join(err, dropSchema())
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, nil, errors.Join(err, dropSchema())
	}
	drop = func() error { pool.Close(); return dropSchema() }
	ups, err := fs.Glob(migrations, "migrations/*.up.sql")
	if err != nil {
		return nil, nil, errors.Join(err, drop())
	}
	for _, up := range ups {
		sql, err := fs.ReadFile(migrations, up)
		if err == nil {
			_, err = pool.Exec(ctx, string(sql))
		}
		if err != nil {
			return nil, nil, errors.Join(fmt.Errorf("apply %s: %w", up, err), drop())
		}
	}
	return &DB{pool: pool}, drop, nil
}

func execOn(ctx context.Context, url, sql string) error {
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, sql)
	return err
}
