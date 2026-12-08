package postgres

import (
	"context"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"sync"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/neblens/kourou/core/domain/model"
)

func emptySchema(t *testing.T) *DB {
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

func TestUpAppliesEveryMigrationOnceAndLeavesExactlyOneDefaultOrganisation(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)

	var wg sync.WaitGroup
	results := make(chan []string, 2)
	errs := make(chan error, 2)
	for range 2 {
		wg.Go(func() {
			applied, err := db.Up(ctx)
			results <- applied
			errs <- err
		})
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent Up: %v", err)
		}
	}
	var applied []string
	for r := range results {
		applied = append(applied, r...)
	}
	again, err := db.Up(ctx)
	if err != nil {
		t.Fatalf("second Up: %v", err)
	}

	want := []string{"20261206120000_init", "20261208120000_drop_export_and_check"}
	if !slices.Equal(applied, want) || len(again) != 0 {
		t.Fatalf("applied = %v then %v, want %v then none", applied, again, want)
	}
	assertOneDefaultOrganisation(t, db)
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
	assertOneDefaultOrganisation(t, db)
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

func TestDroppingExportQueuesThePurgeOfEveryStoredBuild(t *testing.T) {
	ctx := context.Background()
	db := emptySchema(t)
	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Down(ctx); err != nil {
		t.Fatal(err)
	}
	organisationID, modelID, versionID, object := uuid.NewV7().String(), uuid.NewV7().String(), uuid.NewV7().String(), uuid.NewV7().String()
	seed := []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO organisations (id, name) VALUES ($1, 'acme')", []any{organisationID}},
		{"INSERT INTO models (id, organisation_id, name) VALUES ($1, $2, 'detector')", []any{modelID, organisationID}},
		{"INSERT INTO versions (id, model_id, name, size, sha256, object, upload_expires_at) VALUES ($1, $2, 'v1', 1, 'abc', $3, now())", []any{versionID, modelID, uuid.NewV7().String()}},
		{"INSERT INTO builds (id, version_id, runtime, quantization, state, size, sha256, object) VALUES ($1, $2, 'onnxruntime', 'none', 'ready', 1, 'def', $3)", []any{uuid.NewV7().String(), versionID, object}},
		{"INSERT INTO builds (id, version_id, runtime, quantization, state) VALUES ($1, $2, 'onnxruntime', 'int8', 'pending')", []any{uuid.NewV7().String(), versionID}},
	}
	for _, s := range seed {
		if _, err := db.pool.Exec(ctx, s.sql, s.args...); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := db.Up(ctx); err != nil {
		t.Fatal(err)
	}

	rows, err := db.pool.Query(ctx, "SELECT organisation_id::text, payload FROM jobs WHERE kind = $1", model.KindPurgeFiles)
	if err != nil {
		t.Fatal(err)
	}
	var got []model.Abandoned
	var organisationIDs []string
	var id string
	var payload []byte
	if _, err := pgx.ForEachRow(rows, []any{&id, &payload}, func() error {
		var files []model.Abandoned
		err := json.Unmarshal(payload, &files)
		organisationIDs = append(organisationIDs, id)
		got = append(got, files...)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	want := []model.Abandoned{{VersionID: versionID, File: "build", Object: object}}
	if !reflect.DeepEqual(got, want) || !slices.Equal(organisationIDs, []string{organisationID}) {
		t.Fatalf("purged %v for organisations %v, want %v for [%s]", got, organisationIDs, want, organisationID)
	}
}
