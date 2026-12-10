package postgres

import (
	"context"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/log/noop"
)

func emptyDatabaseURL(t *testing.T) string {
	t.Helper()
	url, drop, err := OpenTestDatabase(context.Background(), os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Error(err)
		}
	})
	return url
}

func open(t *testing.T, url, role string) *DB {
	t.Helper()
	db, err := Open(context.Background(), url, role)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

func emptyDatabase(t *testing.T) *DB {
	t.Helper()
	return open(t, emptyDatabaseURL(t), "")
}

func migratedDatabase(t *testing.T) (*DB, string) {
	t.Helper()
	url := emptyDatabaseURL(t)
	db := open(t, url, "")
	for _, svc := range []Service{Admin, API} {
		if _, err := db.Up(context.Background(), svc); err != nil {
			t.Fatal(err)
		}
	}
	return db, url
}

func assertOneDefaultOrganisation(t *testing.T, db *DB) {
	t.Helper()
	var count int
	var id string
	if err := db.pool.QueryRow(context.Background(), "SELECT count(*), coalesce(min(id::text), '') FROM organisations WHERE name = 'default'").Scan(&count, &id); err != nil {
		t.Fatal(err)
	}
	if u, err := uuid.Parse(id); count != 1 || err != nil || u[6]>>4 != 7 {
		t.Fatalf("default organisations = %d with id %q, want 1 with a UUID v7", count, id)
	}
}

func TestUpAppliesEachServiceMigrationsOnceAndLeavesExactlyOneDefaultOrganisation(t *testing.T) {
	ctx := context.Background()
	db := emptyDatabase(t)

	var wg sync.WaitGroup
	var mu sync.Mutex
	var applied []string
	errs := make(chan error, 4)
	for _, svc := range []Service{Admin, Admin, API, API} {
		wg.Go(func() {
			names, err := db.Up(ctx, svc)
			mu.Lock()
			for _, name := range names {
				applied = append(applied, svc.Schema+"/"+name)
			}
			mu.Unlock()
			errs <- err
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Up: %v", err)
		}
	}
	slices.Sort(applied)
	again, err := db.Up(ctx, Admin)
	if err != nil {
		t.Fatalf("second Up: %v", err)
	}

	files, err := fs.Glob(migrations, "migrations/*/*.up.sql")
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, f := range files {
		want = append(want, strings.TrimSuffix(strings.TrimPrefix(f, "migrations/"), ".up.sql"))
	}
	if !slices.Equal(applied, want) || len(again) != 0 {
		t.Fatalf("applied = %v then %v, want %v then none", applied, again, want)
	}
	assertOneDefaultOrganisation(t, db)
}

func downTo(t *testing.T, db *DB, svc Service, target string) {
	t.Helper()
	for {
		reverted, err := db.Down(context.Background(), svc)
		if err != nil {
			t.Fatal(err)
		}
		if reverted == target || reverted == "" {
			return
		}
	}
}

func TestEachServiceIsPendingUntilItsOwnUp(t *testing.T) {
	ctx := context.Background()
	db := emptyDatabase(t)
	pending := func(svc Service) bool {
		t.Helper()
		p, err := db.Pending(ctx, svc)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := db.Up(ctx, Admin); err != nil {
		t.Fatal(err)
	}

	admin, api := pending(Admin), pending(API)

	if admin || !api {
		t.Fatalf("after admin Up: admin pending = %v, api pending = %v, want false, true", admin, api)
	}
}

func TestDownRevertsEveryMigrationAndUpReappliesThem(t *testing.T) {
	ctx := context.Background()
	db, _ := migratedDatabase(t)

	downTo(t, db, API, "")
	downTo(t, db, Admin, "")

	rows, err := db.pool.Query(ctx, "SELECT table_schema || '.' || table_name FROM information_schema.tables WHERE table_schema NOT IN ('pg_catalog', 'information_schema') AND table_name <> 'schema_migrations'")
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 0 {
		t.Fatalf("tables left after Down = %v, want none", tables)
	}
	for _, svc := range []Service{API, Admin} {
		if _, err := db.Up(ctx, svc); err != nil {
			t.Fatalf("Up %s after Down: %v", svc.Schema, err)
		}
	}
	assertOneDefaultOrganisation(t, db)
}

func TestPendingRefusesADatabaseNewerThanTheBinary(t *testing.T) {
	ctx := context.Background()
	db, _ := migratedDatabase(t)
	if _, err := db.pool.Exec(ctx, "INSERT INTO api.schema_migrations (version, name) VALUES ('29991231235959', 'future')"); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Pending(ctx, API); err == nil {
		t.Fatal("Pending = nil error, want an error")
	}
}

func TestResetRevertsOnlyItsServiceTablesAndReappliesItsMigrations(t *testing.T) {
	ctx := context.Background()
	db, _ := migratedDatabase(t)
	if _, err := db.pool.Exec(ctx, "CREATE TABLE public.stray (id int)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "INSERT INTO organisations (id, name) VALUES ($1, 'acme')", uuid.NewV7().String()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Models(noop.NewLoggerProvider()).CreateModel(ctx, defaultOrganisation(t, db), "detector", "detector", onnxBuild); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Reset(ctx, Admin); err != nil {
		t.Fatalf("Reset: %v", err)
	}

	var stray bool
	var organisations []string
	var models int
	if err := db.pool.QueryRow(ctx, "SELECT to_regclass('public.stray') IS NOT NULL, (SELECT array_agg(name) FROM organisations), (SELECT count(*) FROM api.models)").Scan(&stray, &organisations, &models); err != nil {
		t.Fatal(err)
	}
	if !stray || !slices.Equal(organisations, []string{"default"}) || models != 1 {
		t.Fatalf("stray table kept = %v, organisations = %v, models = %d, want true, [default], 1", stray, organisations, models)
	}
}
