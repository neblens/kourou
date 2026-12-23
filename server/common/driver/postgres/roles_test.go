package postgres

import (
	"context"
	"crypto/rand"
	"errors"
	neturl "net/url"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestEachRoleSeesOnlyItsSchema(t *testing.T) {
	_, url := migratedDatabase(t)
	roles := map[string]*DB{APIRole: open(t, url, APIRole), AdminRole: open(t, url, AdminRole)}
	tests := []struct {
		name  string
		role  string
		query string
	}{
		{"api reads service accounts", APIRole, "SELECT 1 FROM service_accounts"},
		{"api reads organizations", APIRole, "SELECT 1 FROM organizations"},
		{"admin reads models", AdminRole, "SELECT 1 FROM api.models"},
		{"api reads the download limit", APIRole, "SELECT admin.download_limit(NULL)"},
		{"api adds download usage", APIRole, "INSERT INTO api.download_usage VALUES (gen_random_uuid(), '2026-01-01', 1)"},
		{"api rewrites download usage", APIRole, "UPDATE api.download_usage SET bytes = 0"},
		{"api deletes download usage", APIRole, "DELETE FROM api.download_usage"},
		{"api rewrites a subscription secret", APIRole, "UPDATE api.subscriptions SET secret = 'x', wrapped_secret = NULL"},
		{"api adds tag download usage", APIRole, "INSERT INTO api.tag_download_usage VALUES (gen_random_uuid(), 'org', 'a', '2026-01-01', 1)"},
		{"api counts the install", APIRole, "SELECT * FROM api.install_counts()"},
		{"api counts what is late in the install", APIRole, "SELECT * FROM api.install_lateness(now(), now())"},
		{"api reads the install instances", APIRole, "SELECT 1 FROM admin.install_instances"},
		{"api records a devices instance", APIRole, "SELECT admin.record_devices_instance('x', 'dev', '{}')"},
		{"api reads storage locations", APIRole, "SELECT id FROM admin.storage_locations"},
		{"admin reads the services API's credentials", AdminRole, "SELECT api_credentials FROM admin.storage_locations"},
		{"admin reads the services API's wrapped credentials", AdminRole, "SELECT api_wrapped_credentials FROM admin.storage_locations"},
		{"admin reads the devices API's credentials", AdminRole, "SELECT devices_credentials FROM admin.storage_locations"},
		{"admin reads the devices API's wrapped credentials", AdminRole, "SELECT devices_wrapped_credentials FROM admin.storage_locations"},
		{"admin moves a location to another bucket", AdminRole, "UPDATE admin.storage_locations SET bucket = 'other'"},
		{"api forgets a devices instance", APIRole, "SELECT admin.forget_devices_instance('x')"},
		{"api reads the devices API's key pair of a location", APIRole, "SELECT * FROM admin.devices_storage_location('x')"},
		{"api lists the organizations of a location", APIRole, "SELECT api.storage_location_organizations('x')"},
		{"admin reads the services API's key pair of a location", AdminRole, "SELECT * FROM admin.api_storage_location('x')"},
		{"admin reads the devices API's key pair of a location", AdminRole, "SELECT * FROM admin.devices_storage_location('x')"},
		{"api counts the builds of an organization", APIRole, "SELECT * FROM api.organization_builds(gen_random_uuid())"},
		{"admin reads an organization's location as the API does", AdminRole, "SELECT * FROM admin.organization_location(gen_random_uuid())"},
		{"admin lists the location names as the API does", AdminRole, "SELECT * FROM admin.storage_location_names()"},
		{"admin reads the rate budgets", AdminRole, "SELECT 1 FROM api.rate_budgets"},
		{"admin spends a rate budget", AdminRole, "SELECT api.spend_rate_budgets('{x}', '{1}', '{1s}')"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := roles[tt.role].pool.Exec(context.Background(), tt.query)

			if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != insufficientPrivilege {
				t.Fatalf("error = %v, want SQLSTATE %s", err, insufficientPrivilege)
			}
		})
	}
}

func TestTheAPIRoleReadsThroughItsFunctions(t *testing.T) {
	_, url := migratedDatabase(t)
	api := open(t, url, APIRole)
	tests := []struct {
		name  string
		query string
	}{
		{"downloaded bytes", "SELECT api.downloaded_bytes(gen_random_uuid(), '2026-01-01')"},
		{"its key pair of a location", "SELECT * FROM admin.api_storage_location('x')"},
		{"whether a location is encrypted", "SELECT admin.has_wrapped_locations()"},
		{"the location of an organization", "SELECT * FROM admin.organization_location(gen_random_uuid())"},
		{"the names of the locations", "SELECT * FROM admin.storage_location_names()"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := api.pool.Exec(context.Background(), tt.query); err != nil {
				t.Fatalf("error = %v, want none", err)
			}
		})
	}
}

func TestTheDevicesRoleRunsOnlyItsFunctions(t *testing.T) {
	_, url := migratedDatabase(t)
	devices := open(t, url, DevicesRole)
	id := "'" + uuid.NewV7().String() + "'"
	allowed := []struct {
		name  string
		query string
	}{
		{"find a downloadable file", "SELECT * FROM api.download_file(" + id + ", " + id + ", " + id + ", " + id + ")"},
		{"add downloaded bytes", "SELECT api.add_downloaded_bytes(" + id + ", '2026-01-01', 1)"},
		{"add a tag's downloaded bytes", "SELECT api.add_tag_downloaded_bytes(" + id + ", 'org', 'a', '2026-01-01', 1)"},
		{"read downloaded bytes", "SELECT api.downloaded_bytes(" + id + ", '2026-01-01')"},
		{"read the download limit", "SELECT admin.download_limit(" + id + ")"},
		{"read the download limits of tags", "SELECT * FROM api.tag_download_limits(" + id + `, '2026-01-01', '{"org": "a"}')`},
		{"check a service account is active", "SELECT admin.service_account_active(" + id + ")"},
		{"record its instance", "SELECT admin.record_devices_instance('x', 'dev', '{}')"},
		{"forget its instance", "SELECT admin.forget_devices_instance('x')"},
		{"read its key pair of a location", "SELECT * FROM admin.devices_storage_location('x')"},
	}
	for _, tt := range allowed {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := devices.pool.Exec(context.Background(), tt.query); err != nil {
				t.Fatalf("error = %v, want none", err)
			}
		})
	}
	denied := []struct {
		name  string
		query string
	}{
		{"read builds", "SELECT 1 FROM api.builds"},
		{"read download usage", "SELECT 1 FROM api.download_usage"},
		{"read tag download usage", "SELECT 1 FROM api.tag_download_usage"},
		{"read tag storage usage", "SELECT 1 FROM api.tag_storage_usage"},
		{"read organizations", "SELECT 1 FROM admin.organizations"},
		{"read service accounts", "SELECT 1 FROM admin.service_accounts"},
		{"authenticate a key", "SELECT * FROM admin.authenticate('')"},
		{"read used storage", "SELECT api.used_storage(" + id + ")"},
		{"count the install", "SELECT * FROM api.install_counts()"},
		{"count what is late in the install", "SELECT * FROM api.install_lateness(now(), now())"},
		{"read the install instances", "SELECT 1 FROM admin.install_instances"},
		{"read storage locations", "SELECT id FROM admin.storage_locations"},
		{"record an api instance", "SELECT admin.record_api_instance('x', 'dev', '{}')"},
		{"forget an api instance", "SELECT admin.forget_api_instance('x')"},
		{"read the services API's key pair of a location", "SELECT * FROM admin.api_storage_location('x')"},
		{"learn whether a location is encrypted", "SELECT admin.has_wrapped_locations()"},
		{"list the organizations of a location", "SELECT api.storage_location_organizations('x')"},
		{"count the builds of an organization", "SELECT * FROM api.organization_builds(" + id + ")"},
		{"read an organization's location", "SELECT * FROM admin.organization_location(" + id + ")"},
		{"list the location names", "SELECT * FROM admin.storage_location_names()"},
		{"read the rate budgets", "SELECT 1 FROM api.rate_budgets"},
		{"spend a rate budget", "SELECT api.spend_rate_budgets('{x}', '{1}', '{1s}')"},
	}
	for _, tt := range denied {
		t.Run(tt.name, func(t *testing.T) {
			_, err := devices.pool.Exec(context.Background(), tt.query)

			if pgErr, ok := errors.AsType[*pgconn.PgError](err); !ok || pgErr.Code != insufficientPrivilege {
				t.Fatalf("error = %v, want SQLSTATE %s", err, insufficientPrivilege)
			}
		})
	}
}

func loginURL(t *testing.T, owner *DB, url, role string) string {
	t.Helper()
	ctx := context.Background()
	login := "test_" + strings.ToLower(rand.Text())
	if _, err := owner.pool.Exec(ctx, "CREATE ROLE "+login+" LOGIN PASSWORD 'test' IN ROLE "+role); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = owner.pool.Exec(context.Background(), "DROP ROLE "+login) })
	u, err := neturl.Parse(url)
	if err != nil {
		t.Fatal(err)
	}
	u.User = neturl.UserPassword(login, "test")
	return u.String()
}

func TestOpenMigratedAcceptsALoginOfEachRoleEvenWhenPublicGrantsNothing(t *testing.T) {
	ctx := context.Background()
	url := emptyDatabaseURL(t)
	owner := open(t, url, "")
	if _, err := owner.pool.Exec(ctx, "REVOKE ALL ON SCHEMA public FROM PUBLIC"); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Up(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for _, role := range processRoles {
		t.Run(role, func(t *testing.T) {
			db, err := OpenMigrated(ctx, loginURL(t, owner, url, role), role, false)

			if err != nil {
				t.Fatal(err)
			}
			db.Close()
		})
	}
}

func TestOpenMigratedAsksEveryRoleForAdminMigrateOnceTheHistoryIsReverted(t *testing.T) {
	ctx := context.Background()
	owner, url := migratedDatabase(t)
	if _, err := owner.Down(ctx); err != nil {
		t.Fatal(err)
	}
	for _, role := range processRoles {
		t.Run(role, func(t *testing.T) {
			_, err := OpenMigrated(ctx, url, role, false)

			if err == nil || !strings.Contains(err.Error(), "admin migrate up") {
				t.Fatalf("error = %v, want one asking for admin migrate up", err)
			}
		})
	}
}

func TestCreateRolesCoversEveryRoleTheMigrationsGrantToAndKeepsExistingOnes(t *testing.T) {
	db, _ := migratedDatabase(t)
	rows, err := db.pool.Query(context.Background(), `SELECT DISTINCT r.rolname FROM (
		SELECT (aclexplode(c.relacl)).grantee FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace WHERE n.nspname IN ('admin', 'api')
		UNION SELECT (aclexplode(p.proacl)).grantee FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname IN ('admin', 'api')
		UNION SELECT (aclexplode(nspacl)).grantee FROM pg_namespace WHERE nspname IN ('admin', 'api')
	) g JOIN pg_roles r ON r.oid = g.grantee WHERE NOT r.rolcanlogin ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	granted, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}

	err = db.CreateRoles(context.Background())

	if err != nil {
		t.Fatalf("CreateRoles with every role existing = %v, want none", err)
	}
	if want := slices.Sorted(slices.Values(processRoles)); !slices.Equal(granted, want) {
		t.Fatalf("roles granted to = %q, want %q", granted, want)
	}
}
