package postgres

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"uuid"

	"github.com/jackc/pgx/v5"
)

//go:embed migrations/*.sql
var migrations embed.FS

const (
	lockKey     = 7_368_211_604
	createTable = "CREATE TABLE IF NOT EXISTS schema_migrations (version text PRIMARY KEY, name text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())"
	tableExists = "SELECT to_regclass('schema_migrations') IS NOT NULL"
)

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
	return applied, db.seedDefaultOrganisation(ctx)
}

func (db *DB) seedDefaultOrganisation(ctx context.Context) error {
	err := pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO organisations (id, name) SELECT $1, 'default' WHERE NOT EXISTS (SELECT 1 FROM organisations)", uuid.NewV7().String())
		return err
	})
	if err != nil {
		return fmt.Errorf("seed default organisation: %w", err)
	}
	return nil
}

func (db *DB) apply(ctx context.Context, base string) (bool, error) {
	version, name, _ := strings.Cut(base, "_")
	done := false
	err := pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, createTable); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migrations WHERE version = $1)", version).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return nil
		}
		up, err := fs.ReadFile(migrations, "migrations/"+base+".up.sql")
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(up)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO schema_migrations (version, name) VALUES ($1, $2)", version, name); err != nil {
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
	if err := tx.QueryRow(ctx, tableExists).Scan(&exists); err != nil || !exists {
		return "", err
	}
	var version string
	err := tx.QueryRow(ctx, "SELECT version FROM schema_migrations ORDER BY version DESC LIMIT 1").Scan(&version)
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
	down, err := fs.ReadFile(migrations, "migrations/"+names[i]+".down.sql")
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, string(down)); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM schema_migrations WHERE version = $1", version); err != nil {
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
	if err := db.pool.QueryRow(ctx, tableExists).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, nil
	}
	rows, err := db.pool.Query(ctx, "SELECT version FROM schema_migrations")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func lock(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey)
	return err
}

// OpenMigrated opens the database, refusing it while a migration is pending.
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
