package postgres

import (
	"context"
	"crypto/rand"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func emptySchema(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	url := os.Getenv("TEST_DATABASE_URL")
	schema := "test_" + strings.ToLower(rand.Text())

	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn, err := pgx.Connect(context.Background(), url)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(context.Background()) }()
		if _, err := conn.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Fatal(err)
		}
	})

	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &DB{pool: pool}
}

func migrated(t *testing.T) *DB {
	t.Helper()
	ctx := context.Background()
	db := emptySchema(t)
	ups, err := fs.Glob(migrations, "migrations/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, up := range ups {
		sql, err := fs.ReadFile(migrations, up)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.pool.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("apply %s: %v", up, err)
		}
	}
	if _, err := db.pool.Exec(ctx, "INSERT INTO organisations (id, name) VALUES ($1, 'default')", uuid.NewV7().String()); err != nil {
		t.Fatal(err)
	}
	return db
}

func knownVersions(t *testing.T) []int64 {
	t.Helper()
	ups, err := fs.Glob(migrations, "migrations/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	var versions []int64
	for _, up := range ups {
		prefix, _, _ := strings.Cut(strings.TrimPrefix(up, "migrations/"), "_")
		version, err := strconv.ParseInt(prefix, 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		versions = append(versions, version)
	}
	return versions
}

func TestPendingComparesTheMigrationsSqlxAppliedWithTheEmbeddedOnes(t *testing.T) {
	const unknown = 29991231235959
	known := knownVersions(t)
	cases := []struct {
		name        string
		applied     []int64
		success     bool
		wantPending bool
		wantErr     string
	}{
		{name: "no migration table", wantPending: true},
		{name: "every migration applied", applied: known, success: true},
		{name: "every migration failed", applied: known, success: false, wantPending: true},
		{name: "a version newer than the binary", applied: append(known, unknown), success: true, wantErr: "newer than this binary"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			db := migrated(t)
			if c.applied != nil {
				if _, err := db.pool.Exec(ctx, "CREATE TABLE _sqlx_migrations (version bigint PRIMARY KEY, success bool NOT NULL)"); err != nil {
					t.Fatal(err)
				}
				if _, err := db.pool.Exec(ctx, "INSERT INTO _sqlx_migrations SELECT unnest($1::bigint[]), $2", c.applied, c.success); err != nil {
					t.Fatal(err)
				}
			}

			pending, err := db.Pending(ctx)

			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("Pending error = %v, want one containing %q", err, c.wantErr)
				}
				return
			}
			if err != nil || pending != c.wantPending {
				t.Fatalf("Pending = %v, %v, want %v, nil", pending, err, c.wantPending)
			}
		})
	}
}
