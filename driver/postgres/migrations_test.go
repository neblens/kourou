package postgres

import (
	"context"
	"crypto/rand"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/neblens/kourou/domain/model"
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

func TestUpLeavesExactlyOneDefaultOrganisation(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)

	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			_, err := db.Up(ctx)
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
	if _, err := db.Up(ctx); err != nil {
		t.Fatalf("second Up: %v", err)
	}

	var count int
	var id string
	if err := db.pool.QueryRow(ctx, "SELECT count(*), coalesce(min(id::text), '') FROM organisations WHERE name = 'default'").Scan(&count, &id); err != nil {
		t.Fatal(err)
	}
	if u, err := uuid.Parse(id); count != 1 || err != nil || u[6]>>4 != 7 {
		t.Fatalf("default organisations = %d with id %q, want 1 with a UUID v7", count, id)
	}
}

func TestPendingUntilUp(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)

	before, err := db.Pending(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := db.Pending(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if !before || after {
		t.Fatalf("pending before Up = %v, after Up = %v, want true, false", before, after)
	}
}

func TestDownRevertsEveryMigrationAndUpReappliesThem(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}

	for {
		reverted, err := db.Down(ctx)
		if err != nil {
			t.Fatalf("Down: %v", err)
		}
		if reverted == "" {
			break
		}
	}

	rows, err := db.pool.Query(ctx, "SELECT table_name FROM information_schema.tables WHERE table_schema = current_schema() AND table_name <> 'schema_migrations'")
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
	if _, err := db.Up(ctx); err != nil {
		t.Fatalf("Up after Down: %v", err)
	}
}

func TestPendingRefusesADatabaseNewerThanTheBinary(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "INSERT INTO schema_migrations (version, name) VALUES ('29991231235959', 'future')"); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Pending(ctx); err == nil {
		t.Fatal("Pending = nil error, want an error")
	}
}

func TestResetRevertsKourouTablesOnlyAndReappliesEveryMigration(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "CREATE TABLE stray (id int)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "INSERT INTO organisations (id, name) VALUES ($1, 'acme')", uuid.NewV7().String()); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Reset(ctx); err != nil {
		t.Fatalf("Reset: %v", err)
	}

	var stray bool
	var organisations []string
	if err := db.pool.QueryRow(ctx, "SELECT to_regclass('stray') IS NOT NULL, (SELECT array_agg(name) FROM organisations)").Scan(&stray, &organisations); err != nil {
		t.Fatal(err)
	}
	if !stray || !slices.Equal(organisations, []string{"default"}) {
		t.Fatalf("stray table kept = %v, organisations = %v, want true, [default]", stray, organisations)
	}
}

func TestUpgradeQueuesTheFilesLeftByUploadsCancelledBeforeTheJobQueue(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)
	names, err := migrationNames()
	if err != nil {
		t.Fatal(err)
	}
	for _, base := range names {
		if versionOf(base) >= "20261125090000" {
			break
		}
		if _, err := db.apply(ctx, base); err != nil {
			t.Fatal(err)
		}
	}
	org, modelID, cancelled, kept := uuid.NewV7().String(), uuid.NewV7().String(), uuid.NewV7().String(), uuid.NewV7().String()
	config, weights := uuid.NewV7().String(), uuid.NewV7().String()
	_, err = db.pool.Exec(ctx, `WITH o AS (INSERT INTO organisations (id, name) VALUES ($1, 'acme')),
		m AS (INSERT INTO models (id, organisation_id, name) VALUES ($2, $1, 'detector')),
		v AS (INSERT INTO versions (id, model_id, name, config_sha256, weights_sha256, upload_expires_at, cancelled_at, config_size, config_object) VALUES
			($3, $2, 'cancelled', 'config', 'weights', now(), now(), 10, $5), ($4, $2, 'kept', 'config', 'weights', now(), NULL, NULL, NULL))
		INSERT INTO uploads (version_id, file, size, object, storage_upload_id, received) VALUES
			($3, 'weights', 20, $6, 'cancelled-upload', 7), ($4, 'weights', 20, $7, 'kept-upload', 3)`,
		org, modelID, cancelled, kept, config, weights, uuid.NewV7().String())
	if err != nil {
		t.Fatal(err)
	}

	if _, err := db.Up(ctx); err != nil {
		t.Fatalf("Up = %v", err)
	}

	want := []model.Abandoned{
		{OrganisationID: org, VersionID: cancelled, File: model.FileConfig, Object: config},
		{OrganisationID: org, VersionID: cancelled, File: model.FileWeights, Object: weights, StorageUploadID: "cancelled-upload"},
	}
	if queued := queuedPurges(t, db); !reflect.DeepEqual(queued, want) {
		t.Fatalf("queued files = %+v, want the cancelled upload's only: %+v", queued, want)
	}
	if usage, err := db.Models().KeyStorage(ctx, org, "team"); err != nil || usage.Untagged != 3 {
		t.Fatalf("used storage = %d (%v), want the 3 bytes the kept upload received", usage.Untagged, err)
	}
}
