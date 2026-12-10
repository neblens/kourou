package postgres

import (
	"context"
	"crypto/rand"
	"errors"
	neturl "net/url"
	"strings"
	"testing"
	"uuid"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestEachRoleSeesOnlyItsSchema(t *testing.T) {
	_, url := migratedDatabase(t)
	roles := map[string]*DB{API.Role: open(t, url, API.Role), Admin.Role: open(t, url, Admin.Role)}
	tests := []struct {
		name  string
		role  string
		query string
	}{
		{"api reads service accounts", API.Role, "SELECT 1 FROM service_accounts"},
		{"api reads organisations", API.Role, "SELECT 1 FROM organisations"},
		{"admin reads models", Admin.Role, "SELECT 1 FROM api.models"},
		{"api reads the download limit", API.Role, "SELECT admin.download_limit(NULL)"},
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

func TestTheDevicesRoleRunsOnlyItsFunctions(t *testing.T) {
	_, url := migratedDatabase(t)
	devices := open(t, url, Devices.Role)
	id := "'" + uuid.NewV7().String() + "'"
	allowed := []struct {
		name  string
		query string
	}{
		{"find a downloadable file", "SELECT * FROM api.download_file(" + id + ", " + id + ", " + id + ", " + id + ")"},
		{"add downloaded bytes", "SELECT api.add_downloaded_bytes(" + id + ", '2026-01-01', 1)"},
		{"read downloaded bytes", "SELECT api.downloaded_bytes(" + id + ", '2026-01-01')"},
		{"read the download limit", "SELECT admin.download_limit(" + id + ")"},
		{"check a service account is active", "SELECT admin.service_account_active(" + id + ")"},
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
		{"read organisations", "SELECT 1 FROM admin.organisations"},
		{"read service accounts", "SELECT 1 FROM admin.service_accounts"},
		{"authenticate a key", "SELECT * FROM admin.authenticate('')"},
		{"read used storage", "SELECT api.used_storage(" + id + ")"},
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

func TestEachRoleChecksPendingMigrationsEvenWhenPublicGrantsNothing(t *testing.T) {
	ctx := context.Background()
	url := emptyDatabaseURL(t)
	owner := open(t, url, "")
	if _, err := owner.pool.Exec(ctx, "REVOKE ALL ON SCHEMA public FROM PUBLIC"); err != nil {
		t.Fatal(err)
	}
	for _, svc := range []Service{Admin, API} {
		if _, err := owner.Up(ctx, svc); err != nil {
			t.Fatal(err)
		}
	}
	for _, svc := range []Service{API, Admin} {
		t.Run(svc.Role, func(t *testing.T) {
			pending, err := open(t, url, svc.Role).Pending(ctx, svc)

			if err != nil || pending {
				t.Fatalf("pending = %v (%v), want false", pending, err)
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

func TestOpenMigratedAcceptsALoginOfItsRole(t *testing.T) {
	owner, url := migratedDatabase(t)
	for _, svc := range []Service{API, Devices} {
		t.Run(svc.Role, func(t *testing.T) {
			db, err := OpenMigrated(context.Background(), loginURL(t, owner, url, svc.Role), svc)

			if err != nil {
				t.Fatal(err)
			}
			db.Close()
		})
	}
}

func TestOpenMigratedAsksForMigrateOnceItsSchemaIsReverted(t *testing.T) {
	ctx := context.Background()
	owner, url := migratedDatabase(t)
	if _, err := owner.Down(ctx, API); err != nil {
		t.Fatal(err)
	}

	_, err := OpenMigrated(ctx, url, API)

	if err == nil || !strings.Contains(err.Error(), "run migrate first") {
		t.Fatalf("error = %v, want one asking for migrate", err)
	}
}

func TestOpenMigratedAsksForThePeerMigrateWhileThePeerSchemaIsOlder(t *testing.T) {
	tests := []struct {
		name    string
		service Service
		peer    Service
	}{
		{"api", API, Admin},
		{"admin", Admin, API},
		{"devices with an older api schema", Devices, API},
		{"devices with an older admin schema", Devices, Admin},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			owner, url := migratedDatabase(t)
			downTo(t, owner, tt.peer, "20261209140000_storage_limit")

			_, err := OpenMigrated(ctx, url, tt.service)

			if want := "run " + tt.peer.Schema + " migrate up first"; err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v, want one containing %q", err, want)
			}
		})
	}
}
