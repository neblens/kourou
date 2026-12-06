package postgres

import (
	"context"
	"os"
	"strings"
	"testing"
)

func migrated(t *testing.T) *DB {
	t.Helper()
	db, drop, err := OpenTestSchema(context.Background(), os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Error(err)
		}
	})
	return db
}

func TestPendingComparesTheMigrationsSqlxAppliedWithTheEmbeddedOnes(t *testing.T) {
	const unknown = 29991231235959
	known, err := migrationVersions()
	if err != nil {
		t.Fatal(err)
	}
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
