package postgres

import (
	"errors"
	"strings"
	"testing"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func TestRegisteredKeyIsNeverStoredInClear(t *testing.T) {
	db, _ := migratedDatabase(t)
	s, key := registeredAccount(t, db)

	var row string
	if err := db.pool.QueryRow(t.Context(), "SELECT row_to_json(s)::text FROM service_accounts s WHERE id = $1", s.ID).Scan(&row); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(row, strings.TrimPrefix(key, "kou_")) {
		t.Fatalf("stored row %s contains the key", row)
	}
}

func registeredAccount(t *testing.T, db *DB) (serviceaccount.ServiceAccount, string) {
	t.Helper()
	o, err := db.Organizations().Create(t.Context(), "acme", model.DefaultLocation)
	if err != nil {
		t.Fatal(err)
	}
	s, key, err := serviceaccount.Register(t.Context(), db.ServiceAccounts(), o.ID, "pipeline")
	if err != nil {
		t.Fatal(err)
	}
	return s, key
}

func rotate(t *testing.T, db *DB, s serviceaccount.ServiceAccount, graceSeconds int64) string {
	t.Helper()
	_, key, err := serviceaccount.Rotate(t.Context(), db.ServiceAccounts(), s.OrganizationID, s.ID, graceSeconds)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func wantAuthenticated(t *testing.T, db *DB, keys map[string]bool) {
	t.Helper()
	for key, want := range keys {
		_, err := serviceaccount.Authenticate(t.Context(), serviceAccounts{db.pool}, key)
		if got := err == nil; got != want {
			t.Fatalf("key %s authenticated = %v (err %v), want %v", key, got, err, want)
		}
	}
}

func TestOldKeyWorksAlongsideTheNewOneOnlyDuringAGrace(t *testing.T) {
	for _, tc := range []struct {
		name         string
		graceSeconds int64
		oldWorks     bool
	}{
		{"during the grace", serviceaccount.DefaultGrace, true},
		{"no grace", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, _ := migratedDatabase(t)
			s, old := registeredAccount(t, db)

			key := rotate(t, db, s, tc.graceSeconds)

			wantAuthenticated(t, db, map[string]bool{old: tc.oldWorks, key: true})
		})
	}
}

func TestOldKeyPastItsGraceIsRefusedAndListedAsGone(t *testing.T) {
	db, _ := migratedDatabase(t)
	s, old := registeredAccount(t, db)
	key := rotate(t, db, s, serviceaccount.DefaultGrace)
	if _, err := db.pool.Exec(t.Context(), "UPDATE service_accounts SET previous_key_expires_at = now() - interval '1 second' WHERE id = $1", s.ID); err != nil {
		t.Fatal(err)
	}

	list, err := db.ServiceAccounts().List(t.Context(), s.OrganizationID, "", 100)

	if err != nil || len(list) != 1 || list[0].PreviousKeyExpiresAt != nil {
		t.Fatalf("service accounts = %+v (err %v), want the one with no previous_key_expires_at", list, err)
	}
	wantAuthenticated(t, db, map[string]bool{old: false, key: true})
}

func TestRotatingDuringAGraceRefusesTheOldestKeyAtOnce(t *testing.T) {
	db, _ := migratedDatabase(t)
	s, first := registeredAccount(t, db)
	second := rotate(t, db, s, serviceaccount.DefaultGrace)

	third := rotate(t, db, s, serviceaccount.DefaultGrace)

	wantAuthenticated(t, db, map[string]bool{first: false, second: true, third: true})
}

func TestWithdrawnAccountAcceptsNeitherKeyAndListsNoOldKey(t *testing.T) {
	db, _ := migratedDatabase(t)
	s, old := registeredAccount(t, db)
	key := rotate(t, db, s, serviceaccount.DefaultGrace)

	if err := serviceaccount.Withdraw(t.Context(), db.ServiceAccounts(), s.OrganizationID, s.ID); err != nil {
		t.Fatal(err)
	}

	wantAuthenticated(t, db, map[string]bool{old: false, key: false})
	list, err := db.ServiceAccounts().List(t.Context(), s.OrganizationID, "", 100)
	if err != nil || len(list) != 1 || list[0].PreviousKeyExpiresAt != nil {
		t.Fatalf("service accounts = %+v (err %v), want the withdrawn one with no previous_key_expires_at", list, err)
	}
}

func TestRotatingAWithdrawnOrAnotherOrganizationsAccountIsNotFound(t *testing.T) {
	db, _ := migratedDatabase(t)
	withdrawn, _ := registeredAccount(t, db)
	if err := serviceaccount.Withdraw(t.Context(), db.ServiceAccounts(), withdrawn.OrganizationID, withdrawn.ID); err != nil {
		t.Fatal(err)
	}
	active, _ := registeredAccount(t, db)
	tests := []struct {
		name           string
		organizationID string
		id             string
	}{
		{"withdrawn", withdrawn.OrganizationID, withdrawn.ID},
		{"another organization's", withdrawn.OrganizationID, active.ID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := serviceaccount.Rotate(t.Context(), db.ServiceAccounts(), tt.organizationID, tt.id, serviceaccount.DefaultGrace)

			if !errors.Is(err, serviceaccount.ErrNotFound) {
				t.Fatalf("error = %v, want %v", err, serviceaccount.ErrNotFound)
			}
		})
	}
}
