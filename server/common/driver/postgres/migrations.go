package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

//go:embed migrations/*.sql
var migrations embed.FS

var processRoles = []string{AdminRole, APIRole, DevicesRole}

const (
	AdminRole   = "kourou_admin"
	APIRole     = "kourou_api"
	DevicesRole = "kourou_devices"

	history               = "admin.schema_migrations"
	lockKey               = 7_368_211_604
	invalidParameterValue = "22023"
	insufficientPrivilege = "42501"
	duplicateObject       = "42710"
)

func file(base, direction string) ([]byte, error) {
	return fs.ReadFile(migrations, "migrations/"+base+"."+direction+".sql")
}

func migrationNames() ([]string, error) {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	var names []string
	for _, e := range entries {
		if base, up := strings.CutSuffix(e.Name(), ".up.sql"); up {
			names = append(names, base)
		} else if !strings.HasSuffix(e.Name(), ".down.sql") {
			return nil, fmt.Errorf("migration %s: name is not <version>_<name>.up|down.sql", e.Name())
		}
	}
	return names, nil
}

func versionOf(base string) string {
	version, _, _ := strings.Cut(base, "_")
	return version
}

func (db *DB) Up(ctx context.Context) ([]string, error) {
	names, err := migrationNames()
	if err != nil {
		return nil, err
	}
	var applied []string
	for _, base := range names {
		done, err := db.apply(ctx, base)
		if err != nil {
			return applied, fmt.Errorf("apply migration %s: %w", base, err)
		}
		if done {
			applied = append(applied, base)
		}
	}
	return applied, nil
}

func (db *DB) apply(ctx context.Context, base string) (bool, error) {
	version, name, _ := strings.Cut(base, "_")
	done := false
	err := pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS admin; CREATE TABLE IF NOT EXISTS "+history+" (version text PRIMARY KEY, name text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())"); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM "+history+" WHERE version = $1)", version).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return nil
		}
		up, err := file(base, "up")
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(up)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO "+history+" (version, name) VALUES ($1, $2)", version, name); err != nil {
			return err
		}
		done = true
		return nil
	})
	return done, err
}

func (db *DB) Down(ctx context.Context) (string, error) {
	names, err := migrationNames()
	if err != nil {
		return "", err
	}
	var reverted string
	err = pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		r, err := revertLatest(ctx, tx, names)
		reverted = r
		return err
	})
	if err != nil {
		return "", fmt.Errorf("revert latest migration: %w", err)
	}
	return reverted, nil
}

func (db *DB) Reset(ctx context.Context) ([]string, error) {
	names, err := migrationNames()
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		for {
			reverted, err := revertLatest(ctx, tx, names)
			if err != nil || reverted == "" {
				return err
			}
		}
	})
	if err != nil {
		return nil, fmt.Errorf("revert every migration: %w", err)
	}
	return db.Up(ctx)
}

func revertLatest(ctx context.Context, tx pgx.Tx, names []string) (string, error) {
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", history).Scan(&exists); err != nil || !exists {
		return "", err
	}
	var version string
	err := tx.QueryRow(ctx, "SELECT version FROM "+history+" ORDER BY version DESC LIMIT 1").Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(names, func(base string) bool { return versionOf(base) == version })
	if i < 0 {
		return "", fmt.Errorf("applied migration %s has no migration file", version)
	}
	down, err := file(names[i], "down")
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, string(down)); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM "+history+" WHERE version = $1", version); err != nil {
		return "", err
	}
	return names[i], nil
}

func (db *DB) Pending(ctx context.Context) (bool, error) {
	names, err := migrationNames()
	if err != nil {
		return false, err
	}
	applied, err := db.appliedVersions(ctx)
	if err != nil {
		return false, fmt.Errorf("read applied migrations: %w", err)
	}
	for _, version := range applied {
		if !slices.ContainsFunc(names, func(base string) bool { return versionOf(base) == version }) {
			return false, fmt.Errorf("applied migration %s has no migration file: the database is newer than this binary", version)
		}
	}
	return len(applied) < len(names), nil
}

func (db *DB) appliedVersions(ctx context.Context) ([]string, error) {
	var exists bool
	if err := db.pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", history).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, nil
	}
	rows, err := db.pool.Query(ctx, "SELECT version FROM "+history)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func lock(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey)
	return err
}

func OpenMigrated(ctx context.Context, url, role string) (*DB, error) {
	db, err := Open(ctx, url, role)
	if err != nil {
		return nil, err
	}
	pending, err := db.Pending(ctx)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && (pgErr.Code == invalidParameterValue || pgErr.Code == insufficientPrivilege) {
		err = fmt.Errorf("migrations are pending or the login role is not a member of %s: run admin migrate up first: %w", role, err)
	} else if err == nil && pending {
		err = errors.New("migrations are pending: run admin migrate up first")
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
