package postgres

import (
	"context"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.opentelemetry.io/otel/log/noop"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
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
	if _, err := db.Up(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	return db, url
}

func recordGrants(context.Context, map[string]string) error { return nil }

func assertOneDefaultOrganization(t *testing.T, db *DB) {
	t.Helper()
	var count int
	var id string
	if err := db.pool.QueryRow(context.Background(), "SELECT count(*), coalesce(min(id::text), '') FROM organizations WHERE name = 'default'").Scan(&count, &id); err != nil {
		t.Fatal(err)
	}
	if u, err := uuid.Parse(id); count != 1 || err != nil || u[6]>>4 != 7 {
		t.Fatalf("default organizations = %d with id %q, want 1 with a UUID v7", count, id)
	}
}

func TestConcurrentUpAppliesEveryMigrationOnceAndLeavesExactlyOneDefaultOrganization(t *testing.T) {
	ctx := context.Background()
	db := emptyDatabase(t)

	var wg sync.WaitGroup
	var mu sync.Mutex
	var applied []string
	errs := make(chan error, 4)
	for range 4 {
		wg.Go(func() {
			names, err := db.Up(ctx, nil)
			mu.Lock()
			applied = append(applied, names...)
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
	again, err := db.Up(ctx, nil)
	if err != nil {
		t.Fatalf("second Up: %v", err)
	}

	files, err := fs.Glob(migrations, "migrations/*.up.sql")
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
	assertOneDefaultOrganization(t, db)
}

func TestDownRevertsMigrationsUntilNoTableIsLeft(t *testing.T) {
	ctx := context.Background()
	db, _ := migratedDatabase(t)

	for {
		reverted, err := db.Down(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if reverted == "" {
			break
		}
	}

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
}

func revertAfter(t *testing.T, db *DB, version string) {
	t.Helper()
	if _, err := db.DownTo(context.Background(), version); err != nil {
		t.Fatal(err)
	}
}

func schemaVersion(t *testing.T, db *DB) string {
	t.Helper()
	version, err := db.Install().SchemaVersion(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return version
}

func columnExists(t *testing.T, db *DB, table, column string) bool {
	t.Helper()
	var exists bool
	if err := db.pool.QueryRow(context.Background(), "SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'api' AND table_name = $1 AND column_name = $2)", table, column).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	return exists
}

func TestDownToRevertsEveryLaterMigrationLatestFirstAndKeepsTheTargets(t *testing.T) {
	ctx := context.Background()
	db := emptyDatabase(t)
	applied, err := db.Up(ctx, recordGrants)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Clone(applied[slices.Index(applied, "20261230120000_install_instances")+1:])
	slices.Reverse(want)

	reverted, err := db.DownTo(ctx, "20261230120000")

	if err != nil || !slices.Equal(reverted, want) {
		t.Fatalf("DownTo = %v, %v, want %v", reverted, err, want)
	}
	if latest, later := schemaVersion(t, db), columnExists(t, db, "builds", "data_key"); latest != "20261230120000" || later {
		t.Fatalf("schema version = %s with a later column kept = %v, want 20261230120000 and no later column", latest, later)
	}
}

func TestDownToRevertsNothingWhenALaterMigrationRefuses(t *testing.T) {
	ctx := context.Background()
	db, _ := migratedDatabase(t)
	if _, err := subscriptionsOf(db).Create(ctx, defaultOrganization(t, db), "https://receiver.example", "", "wrapped", 1); err != nil {
		t.Fatal(err)
	}
	before := schemaVersion(t, db)

	reverted, err := db.DownTo(ctx, "20261230120000")

	if after := schemaVersion(t, db); err == nil || len(reverted) != 0 || after != before {
		t.Fatalf("DownTo = %v, %v, then schema version %s, want an error, no name and %s", reverted, err, after, before)
	}
}

func TestDownToAVersionTheBinaryDoesNotHoldIsRefusedAndRevertsNothing(t *testing.T) {
	db, _ := migratedDatabase(t)
	before := schemaVersion(t, db)

	reverted, err := db.DownTo(context.Background(), "20261230120001")

	if after := schemaVersion(t, db); err == nil || len(reverted) != 0 || after != before {
		t.Fatalf("DownTo = %v, %v, then schema version %s, want an error, no name and %s", reverted, err, after, before)
	}
}

func TestRollingBackBuildDataKeysIsRefusedWhileABuildIsEncrypted(t *testing.T) {
	ctx := context.Background()
	db, repo, orgID, modelID := modelSchema(t)
	f, _ := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	if _, err := db.pool.Exec(ctx, "UPDATE api.builds SET data_key = 'wrapped' WHERE id = $1", f.BuildID); err != nil {
		t.Fatal(err)
	}
	revertAfter(t, db, "20261231120000")

	_, err := db.Down(ctx)

	if kept := columnExists(t, db, "builds", "data_key"); err == nil || !kept {
		t.Fatalf("Down = %v with the data key column kept = %v, want an error and the column kept", err, kept)
	}
}

func TestRollingBackSubscriptionSecretsIsRefusedWhileASecretIsWrapped(t *testing.T) {
	ctx := context.Background()
	db, _ := migratedDatabase(t)
	if _, err := subscriptionsOf(db).Create(ctx, defaultOrganization(t, db), "https://receiver.example", "", "wrapped", 1); err != nil {
		t.Fatal(err)
	}
	revertAfter(t, db, "20270101120000")

	_, err := db.Down(ctx)

	if kept := columnExists(t, db, "subscriptions", "wrapped_secret"); err == nil || !kept {
		t.Fatalf("Down = %v with the wrapped secret column kept = %v, want an error and the column kept", err, kept)
	}
}

func TestBuildDataKeysLowersAFileSizeCapAboveTheNewMaximumAndKeepsTheInstallDefault(t *testing.T) {
	ctx := context.Background()
	db, _ := migratedDatabase(t)
	revertAfter(t, db, "20261231120000")
	if _, err := db.Down(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "UPDATE organizations SET max_file_size = $1 WHERE name = 'default'", int64(organization.MaxFileCap+1)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "INSERT INTO organizations (id, name) VALUES ($1, 'acme')", uuid.NewV7().String()); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Up(ctx, nil); err != nil {
		t.Fatal(err)
	}

	var lowered int64
	var installDefault bool
	if err := db.pool.QueryRow(ctx, "SELECT (SELECT max_file_size FROM organizations WHERE name = 'default'), (SELECT max_file_size IS NULL FROM organizations WHERE name = 'acme')").Scan(&lowered, &installDefault); err != nil {
		t.Fatal(err)
	}
	if lowered != organization.MaxFileCap || !installDefault {
		t.Fatalf("caps = %d and install default kept = %v, want %d and true", lowered, installDefault, int64(organization.MaxFileCap))
	}
}

func TestTheUpgradeForgetsTheKeyOfAnUploadCanceledBeforeItAndKeepsTheOneOfAnUploadInProgress(t *testing.T) {
	ctx := context.Background()
	db, repo, orgID, modelID := modelSchema(t)
	revertAfter(t, db, "20270103120000")
	canceled, _ := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	uploading, _ := pendingBuild(t, repo, orgID, modelID, time.Now().Add(time.Hour))
	if _, err := db.pool.Exec(ctx, "UPDATE api.builds SET data_key = 'wrapped', canceled_at = CASE WHEN id = $1 THEN now() END", canceled.BuildID); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Up(ctx, nil); err != nil {
		t.Fatal(err)
	}

	var keyed []string
	err := db.pool.QueryRow(ctx, "SELECT array_agg(id::text) FROM api.builds WHERE data_key IS NOT NULL").Scan(&keyed)
	if want := []string{uploading.BuildID}; err != nil || !slices.Equal(keyed, want) {
		t.Fatalf("builds with a key = %v, %v, want only the upload in progress %v", keyed, err, want)
	}
}

func TestPendingRefusesADatabaseNewerThanTheBinary(t *testing.T) {
	ctx := context.Background()
	db, _ := migratedDatabase(t)
	if _, err := db.pool.Exec(ctx, "INSERT INTO admin.schema_migrations (version, name) VALUES ('29991231235959', 'future')"); err != nil {
		t.Fatal(err)
	}

	if _, _, err := db.Pending(ctx); err == nil {
		t.Fatal("Pending = nil error, want an error")
	}
}

func TestAGrantStepHoldsOnlyThePoliciesItChangesAndOneWithoutAnyIsRefused(t *testing.T) {
	tests := []struct {
		name string
		base string
		want []string
	}{
		{"the first grants", "20270102120000_key_service_grants", []string{"api", "devices", "rewrap"}},
		{"the admin process's", "20270107120000_admin_key_service_grant", []string{"admin"}},
		{"none", "20270101120000_subscription_secrets", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			templates, err := policyTemplates(tt.base)

			if got := slices.Sorted(maps.Keys(templates)); !slices.Equal(got, tt.want) || (err != nil) != (tt.want == nil) {
				t.Fatalf("policies = %v, %v, want %v", got, err, tt.want)
			}
		})
	}
}

func TestRevertingAGrantStepRemovesOnlyItsHistoryRow(t *testing.T) {
	ctx := context.Background()
	db, _ := migratedDatabase(t)
	if _, err := db.Up(ctx, recordGrants); err != nil {
		t.Fatal(err)
	}
	revertAfter(t, db, "20270102120000")

	reverted, err := db.Down(ctx)

	latest := schemaVersion(t, db)
	if err != nil || reverted != "20270102120000_key_service_grants" || latest != "20270101120000" || !columnExists(t, db, "subscriptions", "wrapped_secret") {
		t.Fatalf("Down = %q, %v, then schema version %q, want the grant step reverted and 20270101120000 kept with its column", reverted, err, latest)
	}
}

func TestAProcessWithAMasterKeyRefusesToStartWhileAGrantStepIsPendingAndOneWithoutStarts(t *testing.T) {
	ctx := context.Background()
	_, url := migratedDatabase(t)

	_, withKeyErr := OpenMigrated(ctx, url, "", true)
	withoutKey, withoutKeyErr := OpenMigrated(ctx, url, "", false)

	if withoutKeyErr != nil {
		t.Fatalf("without a master key = %v, want it to start", withoutKeyErr)
	}
	withoutKey.Close()
	if want := "key service grants are pending: run admin migrate up with MIGRATE_MASTER_KEY_TOKEN"; withKeyErr == nil || withKeyErr.Error() != want {
		t.Fatalf("with a master key = %v, want %q", withKeyErr, want)
	}
}

func TestResetRevertsEveryKourouTableAndKeepsUnrelatedOnes(t *testing.T) {
	ctx := context.Background()
	db, _ := migratedDatabase(t)
	if _, err := db.pool.Exec(ctx, "CREATE TABLE public.stray (id int)"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, "INSERT INTO organizations (id, name) VALUES ($1, 'acme')", uuid.NewV7().String()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Models(noop.NewLoggerProvider(), organization.MinPendingNotifications).CreateModel(ctx, defaultOrganization(t, db), "detector", "detector", onnxBuild, nil, model.Idempotency{}); err != nil {
		t.Fatal(err)
	}

	if _, err := db.Reset(ctx, nil); err != nil {
		t.Fatalf("Reset: %v", err)
	}

	var stray bool
	var organizations []string
	var models int
	if err := db.pool.QueryRow(ctx, "SELECT to_regclass('public.stray') IS NOT NULL, (SELECT array_agg(name) FROM organizations), (SELECT count(*) FROM api.models)").Scan(&stray, &organizations, &models); err != nil {
		t.Fatal(err)
	}
	if !stray || !slices.Equal(organizations, []string{"default"}) || models != 0 {
		t.Fatalf("stray table kept = %v, organizations = %v, models = %d, want true, [default], 0", stray, organizations, models)
	}
}
