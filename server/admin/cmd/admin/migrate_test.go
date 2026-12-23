package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"uuid"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/server/common/driver/keys"
	"github.com/neblens/kourou/server/common/driver/keys/transit"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
	"github.com/neblens/kourou/server/common/driver/postgres"
)

const unreachableTransit = "http://openbao.invalid:8200/v1/kourou/transit"

func throwawayLogin(t *testing.T) string {
	t.Helper()
	login, drop := postgres.NewTestLogin(os.Getenv("TEST_DATABASE_URL"))
	t.Cleanup(func() {
		if err := drop(); err != nil {
			t.Error(err)
		}
	})
	return login
}

func output(db *postgres.DB, step func(context.Context, func(string, ...any), *postgres.DB) error) (string, error) {
	var out strings.Builder
	err := step(context.Background(), func(format string, args ...any) { fmt.Fprintf(&out, format, args...) }, db)
	return out.String(), err
}

func migrateUp(db *postgres.DB, cfg transit.Config) (string, error) {
	return output(db, up(nil, keys.Config{Driver: "transit", Transit: cfg}))
}

func newOrganization(t *testing.T, db *postgres.DB) string {
	t.Helper()
	org, err := db.Organizations().Create(context.Background(), "org-"+strings.ToLower(rand.Text()), model.DefaultLocation)
	if err != nil {
		t.Fatal(err)
	}
	return org.ID
}

func removePoliciesAfter(t *testing.T, cfg transit.Config) {
	t.Helper()
	t.Cleanup(func() {
		for _, suffix := range []string{"admin", "api", "devices", "rewrap"} {
			if err := transittest.DeletePolicy(cfg, cfg.Name+"-"+suffix); err != nil {
				t.Error(err)
			}
		}
	})
}

func grantsPending(t *testing.T, db *postgres.DB) bool {
	t.Helper()
	_, grants, err := db.Pending(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return grants
}

func plaintextSubscriptions(t *testing.T, db *postgres.DB, secrets ...string) (string, []string) {
	t.Helper()
	org := newOrganization(t, db)
	var ids []string
	for i, secret := range secrets {
		s, err := db.Subscriptions(organization.MinPendingNotifications).Create(context.Background(), org, fmt.Sprintf("https://%d.example.com/hook", i), secret, "", organization.MinPendingNotifications)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, s.ID)
	}
	return org, ids
}

var (
	apiPair     = location.Credentials{AccessKeyID: "api-id", SecretAccessKey: "api-secret"}
	devicesPair = location.Credentials{AccessKeyID: "devices-id", SecretAccessKey: "devices-secret"}
)

func declareLocation(t *testing.T, db *postgres.DB, keys model.Keys, name string) {
	t.Helper()
	d := location.Declaration{Name: name, Bucket: "acme-models", CredentialPairs: location.CredentialPairs{API: &apiPair, Devices: &devicesPair}}
	if _, err := location.Create(context.Background(), db.Locations(), keys, d); err != nil {
		t.Fatal(err)
	}
}

func TestMigrateUpSetsOnlyTheLoginsWithAPasswordAndPrintsThemWithoutThePassword(t *testing.T) {
	db := migratedTestDB(t)
	set, unset := throwawayLogin(t), throwawayLogin(t)

	out, err := output(db, up([]login{{set, postgres.APIRole, "api-secret"}, {unset, postgres.DevicesRole, ""}}, keys.Config{Driver: "transit", Transit: transit.Config{URL: unreachableTransit, Name: "kourou"}}))

	if want := "no pending migration\nlogin set: " + set + "\n"; err != nil || out != want {
		t.Fatalf("output = %q, %v, want %q", out, err, want)
	}
}

func TestMigrateUpWithAnAdminTokenAddsAMissingGrantAndKeepsTheMasterKey(t *testing.T) {
	ctx := context.Background()
	db := emptyTestDB(t)
	masterKey, cfg := transittest.NewKeys(t)
	removePoliciesAfter(t, cfg)
	readOnly, err := transit.Policies(cfg, map[string]string{"api": `path "<mount>/keys/<key>" { capabilities = ["read"] }`})
	if err != nil {
		t.Fatal(err)
	}
	if err := transit.WritePolicies(ctx, cfg, readOnly); err != nil {
		t.Fatal(err)
	}
	wrapped, err := masterKey.Wrap(ctx, []byte("kept"))
	if err != nil {
		t.Fatal(err)
	}

	out, err := migrateUp(db, cfg)

	api, readErr := transittest.ReadPolicy(cfg, cfg.Name+"-api")
	plain, unwrapErr := masterKey.Unwrap(ctx, wrapped)
	if err != nil || readErr != nil || unwrapErr != nil {
		t.Fatalf("migrate up = %v, read policy = %v, unwrap = %v, want no error", err, readErr, unwrapErr)
	}
	if !strings.Contains(api, "/encrypt/"+cfg.Name+`" { capabilities = ["update"] }`) || string(plain) != "kept" || grantsPending(t, db) || strings.Contains(out, cfg.Token) {
		t.Fatalf("api policy = %q, unwrapped %q, grants pending = %v, output = %q, want encrypt granted, kept, none pending, no token printed", api, plain, grantsPending(t, db), out)
	}
}

func TestMigrateUpWithoutATokenStopsNamingEachPolicyAndKeepsTheSQLMigrationsBeforeIt(t *testing.T) {
	db := emptyTestDB(t)

	_, err := migrateUp(db, transit.Config{URL: unreachableTransit, Name: "kourou"})

	latest, versionErr := db.Install().SchemaVersion(context.Background())
	if versionErr != nil || latest != "20270101120000" {
		t.Fatalf("schema version = %q, %v, want 20270101120000 with the grant step unrecorded", latest, versionErr)
	}
	for _, want := range []string{
		"MIGRATE_MASTER_KEY_TOKEN",
		"MIGRATE_MASTER_KEY_GRANTS_APPLIED=true",
		"policy kourou-api:\npath \"kourou/transit/keys/kourou\"",
		"policy kourou-devices:\npath \"kourou/transit/keys/kourou\"",
		"policy kourou-rewrap:\npath \"kourou/transit/keys/kourou\"",
	} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("migrate up = %v, want an error holding %q", err, want)
		}
	}
}

func TestMigrateUpWritesThePoliciesInTheChosenNamespaceWithPathsRelativeToIt(t *testing.T) {
	tests := []struct {
		name      string
		namespace string
		wantBase  string
		wantMount string
	}{
		{"none, so the root", "", "/v1/", "team/kourou/transit"},
		{"the mount's own", "team/kourou", "/v1/team/kourou/", "transit"},
		{"one above the mount's", "/team/", "/v1/team/", "kourou/transit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			got := map[string]string{}
			service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct{ Policy string }
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				mu.Lock()
				defer mu.Unlock()
				got[r.URL.Path], _, _ = strings.Cut(body.Policy, "\n")
				w.WriteHeader(http.StatusNoContent)
			}))
			t.Cleanup(service.Close)

			_, err := migrateUp(emptyTestDB(t), transit.Config{URL: service.URL + "/v1/team/kourou/transit", Name: "kourou", Token: "admin-token", Namespace: tt.namespace})

			readKey := `path "` + tt.wantMount + `/keys/kourou" { capabilities = ["read"] }`
			want := map[string]string{
				tt.wantBase + "sys/policies/acl/kourou-admin":   readKey,
				tt.wantBase + "sys/policies/acl/kourou-api":     readKey,
				tt.wantBase + "sys/policies/acl/kourou-devices": readKey,
				tt.wantBase + "sys/policies/acl/kourou-rewrap":  readKey,
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil || !maps.Equal(got, want) {
				t.Fatalf("migrate up = %v, wrote %v, want %v", err, got, want)
			}
		})
	}
}

func TestMigrateUpRefusesANamespaceThatDoesNotHoldTheMasterKeyAndRecordsNothing(t *testing.T) {
	db := emptyTestDB(t)

	_, err := migrateUp(db, transit.Config{URL: unreachableTransit, Name: "kourou", Token: "admin-token", Namespace: "kour"})

	if want := `master key namespace "kour" does not hold the Transit mount "kourou/transit"`; err == nil || !strings.Contains(err.Error(), want) || !grantsPending(t, db) {
		t.Fatalf("migrate up = %v with grants pending = %v, want %q and the step pending", err, grantsPending(t, db), want)
	}
}

func TestMigrateUpWithoutATokenNamesTheNamespaceOfEachPolicyToApply(t *testing.T) {
	_, err := migrateUp(emptyTestDB(t), transit.Config{URL: unreachableTransit, Name: "kourou", Namespace: "kourou"})

	if want := "policy kourou-api in namespace kourou:\npath \"transit/keys/kourou\""; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("migrate up = %v, want an error holding %q", err, want)
	}
}

func TestMigrateUpWithGrantsAppliedRecordsThePendingGrantStepWithoutCallingTheKeyService(t *testing.T) {
	t.Setenv("MIGRATE_MASTER_KEY_GRANTS_APPLIED", "true")
	var calls atomic.Int32
	service := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(service.Close)
	db := emptyTestDB(t)

	out, err := migrateUp(db, transit.Config{URL: service.URL + "/v1/kourou/transit", Name: "kourou", Token: "admin-token"})

	if err != nil || calls.Load() != 0 || grantsPending(t, db) {
		t.Fatalf("migrate up = %v with %d key service calls and grants pending = %v, want none and none", err, calls.Load(), grantsPending(t, db))
	}
	for _, name := range []string{"kourou-admin", "kourou-api", "kourou-devices", "kourou-rewrap"} {
		if !strings.Contains(out, "policy "+name+":\npath \"kourou/transit/keys/kourou\"") {
			t.Fatalf("output = %q, want the full text of %s, recorded without being written", out, name)
		}
	}
}

func TestGrantsCountAsAppliedByHandOnlyWhenTheVariableIsTrue(t *testing.T) {
	tests := []struct {
		value   string
		want    bool
		wantErr string
	}{
		{"true", true, ""},
		{"false", false, ""},
		{"", false, ""},
		{"yes", false, `MIGRATE_MASTER_KEY_GRANTS_APPLIED is "yes": use true or false`},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			t.Setenv("MIGRATE_MASTER_KEY_GRANTS_APPLIED", tt.value)

			got, err := grantsAppliedByHand()

			if got != tt.want || (err == nil) != (tt.wantErr == "") || err != nil && err.Error() != tt.wantErr {
				t.Fatalf("grants applied = %v, %v, want %v, %q", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestMigrateUpStopsWithTheKeyServiceReasonWhenItRefusesAPolicyAndRecordsNothing(t *testing.T) {
	db := emptyTestDB(t)
	cfg := transit.Config{URL: os.Getenv("TEST_MASTER_KEY_URL"), Name: "denied-" + uuid.NewV7().String(), Token: os.Getenv("TEST_MASTER_KEY_TOKEN")}

	_, err := migrateUp(db, cfg)

	if err == nil || !strings.Contains(err.Error(), "permission denied") || !grantsPending(t, db) {
		t.Fatalf("migrate up = %v with grants pending = %v, want permission denied and the step pending", err, grantsPending(t, db))
	}
}

func TestMigrateUpWithATokenEncryptsPlaintextSecretsEvenWithTwoRunsAtOnceAndTheyStillUnwrapToTheSigningSecret(t *testing.T) {
	ctx := context.Background()
	db := migratedTestDB(t)
	masterKey, cfg := transittest.NewKeys(t)
	org, ids := plaintextSubscriptions(t, db, "plain-secret")

	var runs sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		runs.Go(func() { _, errs[i] = migrateUp(db, cfg) })
	}
	runs.Wait()

	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("migrate up = %v and %v, want both to succeed", errs[0], errs[1])
	}
	stored := storedSubscription(t, db.Subscriptions(organization.MinPendingNotifications), org, ids[0])
	plain, err := masterKey.Unwrap(ctx, stored.WrappedSecret)
	if stored.Secret != "" || err != nil || string(plain) != "plain-secret" {
		t.Fatalf("stored secret = %q, wrapped unwrapping to %q, %v, want only a wrapped plain-secret", stored.Secret, plain, err)
	}
}

func migratedInstall(t *testing.T) *postgres.DB {
	t.Helper()
	url := emptyTestDatabaseURL(t)
	db := openTestDB(t, url)
	if _, err := db.Up(context.Background(), postgres.SkipTestGrants); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MIGRATE_DATABASE_URL", url)
	return db
}

func migrateWith(releases string, args ...string) (string, error) {
	var out strings.Builder
	cmd := migrateCommand(releases)
	cmd.SetArgs(args)
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	err := cmd.ExecuteContext(context.Background())
	return out.String(), err
}

func migrateDownTo(releases, to string) (string, error) {
	return migrateWith(releases, "down", "--to", to, "--yes")
}

func unsetMasterKey(t *testing.T) {
	t.Helper()
	for _, setting := range []string{"DRIVER", "URL", "NAME", "TOKEN", "NAMESPACE", "GRANTS_APPLIED"} {
		t.Setenv("MIGRATE_MASTER_KEY_"+setting, "")
	}
}

func TestMigrateUpAndResetWithoutAMasterKeyAreRefusedWithNothingAppliedOrReverted(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		applied string
	}{
		{"up", []string{"up"}, "20270109120000"},
		{"reset", []string{"reset", "--yes"}, "20270110120000"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			unsetMasterKey(t)
			db := migratedInstall(t)
			if _, err := db.DownTo(context.Background(), tt.applied); err != nil {
				t.Fatal(err)
			}
			org := newOrganization(t, db)

			_, err := migrateWith("", tt.args...)

			latest, versionErr := db.Install().SchemaVersion(context.Background())
			if versionErr != nil || latest != tt.applied {
				t.Fatalf("schema version = %q, %v, want %q untouched", latest, versionErr, tt.applied)
			}
			if _, err := db.Organizations().ByID(context.Background(), org); err != nil {
				t.Fatalf("organization = %v, want it kept", err)
			}
			if want := "MIGRATE_MASTER_KEY_DRIVER"; err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "kouadm compose up <dir>") {
				t.Fatalf("migrate %s = %v, want an error naming %s and kouadm compose up", tt.name, err, want)
			}
		})
	}
}

func TestMigrateDownAndRolesNeedNoMasterKey(t *testing.T) {
	unsetMasterKey(t)
	migratedInstall(t)

	_, rolesErr := migrateWith("", "roles")
	out, downErr := migrateWith("", "down", "--yes")

	if want := "migration reverted: 20270110120000_rate_budgets\n"; rolesErr != nil || downErr != nil || out != want {
		t.Fatalf("roles = %v, down = %q, %v, want both to succeed and %q", rolesErr, out, downErr, want)
	}
}

func TestMigrateDownToAReleaseLeavesTheSchemaAtItsVersionAndPrintsEachRevertedMigration(t *testing.T) {
	db := migratedInstall(t)

	out, err := migrateDownTo("v0.1.1=20261221120000,v0.2.0-rc.2=20261230120000", "v0.2.0-rc.2")

	latest, versionErr := db.Install().SchemaVersion(context.Background())
	if err != nil || versionErr != nil || latest != "20261230120000" {
		t.Fatalf("migrate down --to = %v, then schema version %q, %v, want 20261230120000", err, latest, versionErr)
	}
	if want := "migration reverted: 20270101120000_subscription_secrets\nmigration reverted: 20261231120000_build_data_keys\n"; !strings.HasSuffix(out, want) {
		t.Fatalf("output = %q, want it to end with %q", out, want)
	}
}

func TestMigrateDownToAReleaseTheBuildDoesNotKnowIsRefusedAndRevertsNothing(t *testing.T) {
	const releases = "v0.1.1=20261221120000,v0.2.0-rc.2=20261230120000"
	tests := []struct {
		name     string
		releases string
		to       string
		want     string
	}{
		{"unknown release", releases, "v9.9.9", `release "v9.9.9" is unknown to this build, which knows v0.1.1, v0.2.0-rc.2`},
		{"empty release", releases, "", `release "" is unknown to this build, which knows v0.1.1, v0.2.0-rc.2`},
		{"development build", "", "v0.1.1", "this is a development build, which knows no release"},
	}
	db := migratedInstall(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := migrateDownTo(tt.releases, tt.to)

			if err == nil || err.Error() != tt.want {
				t.Fatalf("migrate down --to = %v, want %q", err, tt.want)
			}
			if sql, _, err := db.Pending(context.Background()); err != nil || sql {
				t.Fatalf("migrations pending = %v, %v, want none reverted", sql, err)
			}
		})
	}
}

func TestMigrateUpWithPlaintextSecretsAndNoTokenStopsNamingTheCount(t *testing.T) {
	db := emptyTestDB(t)
	t.Setenv("MIGRATE_MASTER_KEY_GRANTS_APPLIED", "true")
	if _, err := migrateUp(db, transit.Config{URL: unreachableTransit, Name: "kourou"}); err != nil {
		t.Fatal(err)
	}
	plaintextSubscriptions(t, db, "first-secret", "second-secret")

	_, err := migrateUp(db, transit.Config{URL: unreachableTransit, Name: "kourou"})

	if want := "2 subscription secrets are stored in plaintext: rerun with MIGRATE_MASTER_KEY_TOKEN"; err == nil || err.Error() != want {
		t.Fatalf("migrate up = %v, want %q", err, want)
	}
}

func TestMigrateUpGrantsTheAdminProcessEncryptionAndNothingThatDecrypts(t *testing.T) {
	_, cfg := transittest.NewKeys(t)
	removePoliciesAfter(t, cfg)

	_, err := migrateUp(emptyTestDB(t), cfg)

	policy, readErr := transittest.ReadPolicy(cfg, cfg.Name+"-admin")
	want := fmt.Sprintf("path \"kourou/transit/keys/%[1]s\" { capabilities = [\"read\"] }\npath \"kourou/transit/encrypt/%[1]s\" { capabilities = [\"update\"] }", cfg.Name)
	if err != nil || readErr != nil || strings.TrimSpace(policy) != want {
		t.Fatalf("migrate up = %v, then admin policy = %q, %v, want %q", err, policy, readErr, want)
	}
}
