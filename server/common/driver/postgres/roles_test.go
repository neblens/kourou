package postgres

import (
	"context"
	"crypto/rand"
	"errors"
	neturl "net/url"
	"strings"
	"testing"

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

	db, err := OpenMigrated(context.Background(), loginURL(t, owner, url, API.Role), API)

	if err != nil {
		t.Fatal(err)
	}
	db.Close()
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			owner, url := migratedDatabase(t)
			if _, err := owner.Down(ctx, tt.peer); err != nil {
				t.Fatal(err)
			}

			_, err := OpenMigrated(ctx, url, tt.service)

			if want := "run " + tt.peer.Schema + " migrate up first"; err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("error = %v, want one containing %q", err, want)
			}
		})
	}
}
