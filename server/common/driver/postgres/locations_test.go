package postgres

import (
	"context"
	"testing"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
)

var (
	typedAPI     = location.Credentials{AccessKeyID: "api-id", SecretAccessKey: "api-secret"}
	typedDevices = location.Credentials{AccessKeyID: "devices-id", SecretAccessKey: "devices-secret"}
)

var declared = location.Declaration{Name: "acme-eu", Bucket: "acme-models", Region: location.DefaultRegion, CredentialPairs: location.CredentialPairs{API: &typedAPI, Devices: &typedDevices}}

func declare(t *testing.T, url string, keys model.Keys) {
	t.Helper()
	if _, err := location.Create(context.Background(), open(t, url, AdminRole).Locations(), keys, declared); err != nil {
		t.Fatal(err)
	}
}

func declareLocation(t *testing.T, url string) {
	t.Helper()
	masterKey, _ := transittest.NewKeys(t)
	declare(t, url, masterKey)
}

func replaceDevicesPair(t *testing.T, url string, keys model.Keys, c location.Credentials) {
	t.Helper()
	if _, err := location.SetCredentials(context.Background(), open(t, url, AdminRole).Locations(), keys, "acme-eu", location.CredentialPairs{Devices: &c}); err != nil {
		t.Fatal(err)
	}
}

func wantStored(t *testing.T, owner *DB, keys model.Keys, api, devices location.Credentials) {
	t.Helper()
	ctx := context.Background()
	var pairs [2]string
	if err := owner.pool.QueryRow(ctx, "SELECT api_wrapped_credentials, devices_wrapped_credentials FROM admin.storage_locations WHERE name = 'acme-eu'").Scan(&pairs[0], &pairs[1]); err != nil {
		t.Fatal(err)
	}
	for i, want := range []location.Credentials{api, devices} {
		got, err := location.Place{WrappedCredentials: pairs[i]}.Unwrap(ctx, keys)
		if err != nil || got != want {
			t.Fatalf("stored credentials = %+v, %v, want %+v", got, err, want)
		}
	}
}

func TestALocationsCredentialsAreStoredEncrypted(t *testing.T) {
	masterKey, _ := transittest.NewKeys(t)
	owner, url := migratedDatabase(t)

	declare(t, url, masterKey)

	wantStored(t, owner, masterKey, typedAPI, typedDevices)
}

func TestReplacingOneKeyPairStoresItEncryptedAndLeavesTheOtherUntouched(t *testing.T) {
	masterKey, _ := transittest.NewKeys(t)
	fresh := location.Credentials{AccessKeyID: "fresh-id", SecretAccessKey: "fresh-secret"}
	owner, url := migratedDatabase(t)
	declare(t, url, masterKey)

	replaceDevicesPair(t, url, masterKey, fresh)

	wantStored(t, owner, masterKey, typedAPI, fresh)
}

func TestRewrappingMovesALocationsCredentialsToTheLatestMasterKeyVersion(t *testing.T) {
	masterKey, cfg := transittest.NewKeys(t)
	owner, url := migratedDatabase(t)
	declare(t, url, masterKey)
	if err := transittest.Rotate(cfg); err != nil {
		t.Fatal(err)
	}

	got, err := owner.RewrapKeys(context.Background(), masterKey.Rewrap)

	if want := (Rewrapped{LocationPairs: 2}); err != nil || got != want {
		t.Fatalf("rewrapped %+v, %v, want %+v", got, err, want)
	}
	if err := transittest.RetireOldVersions(cfg); err != nil {
		t.Fatal(err)
	}
	wantStored(t, owner, masterKey, typedAPI, typedDevices)
}
