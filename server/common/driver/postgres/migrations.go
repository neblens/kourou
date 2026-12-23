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

//go:embed migrations/*.sql migrations/*.hcl
var migrations embed.FS

var (
	processRoles   = []string{AdminRole, APIRole, DevicesRole}
	policySuffixes = []string{"api", "devices", "rewrap", "admin"}
)

type Grant func(ctx context.Context, policies map[string]string) error

type step struct {
	base   string
	grants bool
}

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

func policyTemplates(base string) (map[string]string, error) {
	templates := map[string]string{}
	for _, suffix := range policySuffixes {
		text, err := fs.ReadFile(migrations, "migrations/"+base+"."+suffix+".hcl")
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		templates[suffix] = string(text)
	}
	if len(templates) == 0 {
		return nil, fmt.Errorf("grant step %s holds no policy", base)
	}
	return templates, nil
}

func migrationSteps() ([]step, error) {
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	var steps []step
	for _, e := range entries {
		base, ext, _ := strings.Cut(e.Name(), ".")
		suffix, policy := strings.CutSuffix(ext, ".hcl")
		switch {
		case ext == "up.sql":
			steps = append(steps, step{base: base})
		case ext == "down.sql":
		case policy && slices.Contains(policySuffixes, suffix):
			if len(steps) == 0 || steps[len(steps)-1].base != base {
				steps = append(steps, step{base: base, grants: true})
			}
		default:
			return nil, fmt.Errorf("migration %s: name is not <version>_<name>.up|down.sql or <version>_<name>.%s.hcl", e.Name(), strings.Join(policySuffixes, "|"))
		}
	}
	return steps, nil
}

func versionOf(base string) string {
	version, _, _ := strings.Cut(base, "_")
	return version
}

func (db *DB) Up(ctx context.Context, grant Grant) ([]string, error) {
	steps, err := migrationSteps()
	if err != nil {
		return nil, err
	}
	var applied []string
	for _, s := range steps {
		if s.grants && grant == nil {
			continue
		}
		done, err := db.apply(ctx, s, grant)
		if err != nil {
			return applied, fmt.Errorf("apply migration %s: %w", s.base, err)
		}
		if done {
			applied = append(applied, s.base)
		}
	}
	return applied, nil
}

func run(ctx context.Context, tx pgx.Tx, s step, grant Grant) error {
	if s.grants {
		templates, err := policyTemplates(s.base)
		if err != nil {
			return err
		}
		return grant(ctx, templates)
	}
	up, err := file(s.base, "up")
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, string(up))
	return err
}

func (db *DB) apply(ctx context.Context, s step, grant Grant) (bool, error) {
	version, name, _ := strings.Cut(s.base, "_")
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
		if err := run(ctx, tx, s, grant); err != nil {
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
	steps, err := migrationSteps()
	if err != nil {
		return "", err
	}
	var reverted string
	err = pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		r, err := revertLatest(ctx, tx, steps, "")
		reverted = r
		return err
	})
	if err != nil {
		return "", fmt.Errorf("revert latest migration: %w", err)
	}
	return reverted, nil
}

func (db *DB) DownTo(ctx context.Context, version string) ([]string, error) {
	steps, err := migrationSteps()
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(steps, func(s step) bool { return versionOf(s.base) == version }) {
		return nil, fmt.Errorf("no migration has version %q", version)
	}
	reverted, err := db.revertLater(ctx, steps, version)
	if err != nil {
		return nil, fmt.Errorf("revert migrations down to %s: %w", version, err)
	}
	return reverted, nil
}

func (db *DB) Reset(ctx context.Context, grant Grant) ([]string, error) {
	steps, err := migrationSteps()
	if err != nil {
		return nil, err
	}
	if _, err := db.revertLater(ctx, steps, ""); err != nil {
		return nil, fmt.Errorf("revert every migration: %w", err)
	}
	return db.Up(ctx, grant)
}

func (db *DB) revertLater(ctx context.Context, steps []step, after string) ([]string, error) {
	var reverted []string
	err := pgx.BeginFunc(ctx, db.pool, func(tx pgx.Tx) error {
		if err := lock(ctx, tx); err != nil {
			return err
		}
		for {
			name, err := revertLatest(ctx, tx, steps, after)
			if err != nil || name == "" {
				return err
			}
			reverted = append(reverted, name)
		}
	})
	return reverted, err
}

func revertLatest(ctx context.Context, tx pgx.Tx, steps []step, after string) (string, error) {
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", history).Scan(&exists); err != nil || !exists {
		return "", err
	}
	var version string
	err := tx.QueryRow(ctx, "SELECT version FROM "+history+" WHERE version > $1 ORDER BY version DESC LIMIT 1", after).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(steps, func(s step) bool { return versionOf(s.base) == version })
	if i < 0 {
		return "", fmt.Errorf("applied migration %s has no migration file", version)
	}
	if !steps[i].grants {
		down, err := file(steps[i].base, "down")
		if err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, string(down)); err != nil {
			return "", err
		}
	}
	if _, err := tx.Exec(ctx, "DELETE FROM "+history+" WHERE version = $1", version); err != nil {
		return "", err
	}
	return steps[i].base, nil
}

func (db *DB) Pending(ctx context.Context) (sql, grants bool, err error) {
	steps, err := migrationSteps()
	if err != nil {
		return false, false, err
	}
	applied, err := db.appliedVersions(ctx)
	if err != nil {
		return false, false, fmt.Errorf("read applied migrations: %w", err)
	}
	for _, version := range applied {
		if !slices.ContainsFunc(steps, func(s step) bool { return versionOf(s.base) == version }) {
			return false, false, fmt.Errorf("applied migration %s has no migration file: the database is newer than this binary", version)
		}
	}
	for _, s := range steps {
		if !slices.Contains(applied, versionOf(s.base)) {
			grants = grants || s.grants
			sql = sql || !s.grants
		}
	}
	return sql, grants, nil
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

func OpenMigrated(ctx context.Context, url, role string, masterKey bool) (*DB, error) {
	db, err := Open(ctx, url, role)
	if err != nil {
		return nil, err
	}
	sql, grants, err := db.Pending(ctx)
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && (pgErr.Code == invalidParameterValue || pgErr.Code == insufficientPrivilege) {
		err = fmt.Errorf("migrations are pending or the login role is not a member of %s: run admin migrate up first: %w", role, err)
	} else if err == nil && sql {
		err = errors.New("migrations are pending: run admin migrate up first")
	} else if err == nil && grants && masterKey {
		err = errors.New("key service grants are pending: run admin migrate up with MIGRATE_MASTER_KEY_TOKEN")
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}
