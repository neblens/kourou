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

//go:embed migrations/admin/*.sql migrations/api/*.sql
var migrations embed.FS

// Service is one process's schema, migrated and tracked on its own.
type Service struct {
	Schema string
	Role   string
	needs  []contract
}

type contract struct {
	schema, probe string
}

var (
	Admin   = Service{Schema: "admin", Role: "kourou_admin", needs: []contract{{"api", "SELECT api.downloaded_bytes(NULL, NULL)"}}}
	API     = Service{Schema: "api", Role: "kourou_api", needs: []contract{{"admin", "SELECT admin.service_account_active(NULL)"}}}
	Devices = Service{Role: "kourou_devices", needs: []contract{
		{"api", "SELECT * FROM api.download_file(NULL, NULL, NULL, NULL)"},
		{"admin", "SELECT admin.service_account_active(NULL)"},
	}}
)

const (
	lockKey               = 7_368_211_604
	invalidParameterValue = "22023"
	insufficientPrivilege = "42501"
)

func (s Service) table() string { return s.Schema + ".schema_migrations" }

func (s Service) file(base, direction string) ([]byte, error) {
	return fs.ReadFile(migrations, "migrations/"+s.Schema+"/"+base+"."+direction+".sql")
}

func (s Service) migrationNames() ([]string, error) {
	entries, err := fs.ReadDir(migrations, "migrations/"+s.Schema)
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

func (db *DB) Up(ctx context.Context, s Service) ([]string, error) {
	names, err := s.migrationNames()
	if err != nil {
		return nil, err
	}
	var applied []string
	for _, base := range names {
		done, err := db.apply(ctx, s, base)
		if err != nil {
			return applied, fmt.Errorf("apply migration %s: %w", base, err)
		}
		if done {
			applied = append(applied, base)
		}
	}
	return applied, nil
}

func (db *DB) apply(ctx context.Context, s Service, base string) (bool, error) {
	version, name, _ := strings.Cut(base, "_")
	done := false
	err := pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+s.Schema+"; CREATE TABLE IF NOT EXISTS "+s.table()+" (version text PRIMARY KEY, name text NOT NULL, applied_at timestamptz NOT NULL DEFAULT now())"); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM "+s.table()+" WHERE version = $1)", version).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return nil
		}
		up, err := s.file(base, "up")
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(up)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO "+s.table()+" (version, name) VALUES ($1, $2)", version, name); err != nil {
			return err
		}
		done = true
		return nil
	})
	return done, err
}

func (db *DB) Down(ctx context.Context, s Service) (string, error) {
	names, err := s.migrationNames()
	if err != nil {
		return "", err
	}
	var reverted string
	err = pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		r, err := revertLatest(ctx, tx, s, names)
		reverted = r
		return err
	})
	if err != nil {
		return "", fmt.Errorf("revert latest migration: %w", err)
	}
	return reverted, nil
}

func (db *DB) Reset(ctx context.Context, s Service) ([]string, error) {
	names, err := s.migrationNames()
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		for {
			reverted, err := revertLatest(ctx, tx, s, names)
			if err != nil || reverted == "" {
				return err
			}
		}
	})
	if err != nil {
		return nil, fmt.Errorf("revert every migration: %w", err)
	}
	return db.Up(ctx, s)
}

func revertLatest(ctx context.Context, tx pgx.Tx, s Service, names []string) (string, error) {
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", s.table()).Scan(&exists); err != nil || !exists {
		return "", err
	}
	var version string
	err := tx.QueryRow(ctx, "SELECT version FROM "+s.table()+" ORDER BY version DESC LIMIT 1").Scan(&version)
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
	down, err := s.file(names[i], "down")
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, string(down)); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM "+s.table()+" WHERE version = $1", version); err != nil {
		return "", err
	}
	return names[i], nil
}

func (db *DB) Pending(ctx context.Context, s Service) (bool, error) {
	names, err := s.migrationNames()
	if err != nil {
		return false, err
	}
	applied, err := db.appliedVersions(ctx, s)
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

func (db *DB) appliedVersions(ctx context.Context, s Service) ([]string, error) {
	var exists bool
	if err := db.pool.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", s.table()).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, nil
	}
	rows, err := db.pool.Query(ctx, "SELECT version FROM "+s.table())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

func lock(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey)
	return err
}

func OpenMigrated(ctx context.Context, url string, s Service) (*DB, error) {
	db, err := Open(ctx, url, s.Role)
	if err != nil {
		return nil, err
	}
	if err = db.checkReady(ctx, s); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func (db *DB) checkReady(ctx context.Context, s Service) error {
	if s.Schema != "" {
		if err := db.checkMigrated(ctx, s); err != nil {
			return err
		}
	}
	for _, c := range s.needs {
		if _, err := db.pool.Exec(ctx, c.probe); err != nil {
			return fmt.Errorf("the %s schema is older than this binary or the login role is not a member of %s: run %s migrate up first: %w", c.schema, s.Role, c.schema, err)
		}
	}
	return nil
}

func (db *DB) checkMigrated(ctx context.Context, s Service) error {
	pending, err := db.Pending(ctx, s)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && (pgErr.Code == invalidParameterValue || pgErr.Code == insufficientPrivilege) {
		return fmt.Errorf("migrations are pending or the login role is not a member of %s: run migrate first: %w", s.Role, err)
	}
	if err != nil {
		return err
	}
	if pending {
		return errors.New("migrations are pending: run migrate first")
	}
	return nil
}
