package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
)

//go:embed migrations/*.sql
var migrations embed.FS

func migrationVersions() ([]int64, error) {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	var versions []int64
	for _, e := range entries {
		base, up := strings.CutSuffix(e.Name(), ".up.sql")
		if !up {
			if !strings.HasSuffix(e.Name(), ".down.sql") {
				return nil, fmt.Errorf("migration %s: name is not <version>_<name>.up|down.sql", e.Name())
			}
			continue
		}
		prefix, _, _ := strings.Cut(base, "_")
		version, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("migration %s: version is not a number", e.Name())
		}
		versions = append(versions, version)
	}
	return versions, nil
}

func (db *DB) Pending(ctx context.Context) (bool, error) {
	known, err := migrationVersions()
	if err != nil {
		return false, err
	}
	applied, err := db.appliedVersions(ctx)
	if err != nil {
		return false, fmt.Errorf("read applied migrations: %w", err)
	}
	for _, version := range applied {
		if !slices.Contains(known, version) {
			return false, fmt.Errorf("applied migration %d has no migration file: the database is newer than this binary", version)
		}
	}
	return len(applied) < len(known), nil
}

func (db *DB) appliedVersions(ctx context.Context) ([]int64, error) {
	var exists bool
	if err := db.pool.QueryRow(ctx, "SELECT to_regclass('_sqlx_migrations') IS NOT NULL").Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, nil
	}
	rows, err := db.pool.Query(ctx, "SELECT version FROM _sqlx_migrations WHERE success")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

func OpenMigrated(ctx context.Context, url string) (*DB, error) {
	db, err := Open(ctx, url)
	if err != nil {
		return nil, err
	}
	pending, err := db.Pending(ctx)
	if err == nil && pending {
		err = errors.New("migrations are pending: run migrate first")
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
