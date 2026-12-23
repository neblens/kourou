package postgres

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
)

var (
	typedAPI     = location.Credentials{AccessKeyID: "api-id", SecretAccessKey: "api-secret"}
	typedDevices = location.Credentials{AccessKeyID: "devices-id", SecretAccessKey: "devices-secret"}
)

type storedPair struct {
	Wrapped     bool
	Credentials location.Credentials
}

type storedPairs struct{ API, Devices storedPair }

func declareAs(t *testing.T, url string, keys model.Keys, name string) error {
	t.Helper()
	admin := open(t, url, AdminRole)
	d := location.Declaration{Name: name, Bucket: "acme-models", CredentialPairs: location.CredentialPairs{API: &typedAPI, Devices: &typedDevices}}
	_, err := location.Create(context.Background(), admin.Locations(), keys, admin.Install(), d)
	return err
}

func declare(t *testing.T, url string, keys model.Keys) {
	t.Helper()
	if err := declareAs(t, url, keys, "acme-eu"); err != nil {
		t.Fatal(err)
	}
}

func replacePairs(t *testing.T, url string, keys model.Keys, pairs location.CredentialPairs) {
	t.Helper()
	admin := open(t, url, AdminRole)
	if _, err := location.SetCredentials(context.Background(), admin.Locations(), keys, admin.Install(), "acme-eu", pairs); err != nil {
		t.Fatal(err)
	}
}

func replaceDevicesPair(t *testing.T, url string, keys model.Keys, c location.Credentials) {
	t.Helper()
	replacePairs(t, url, keys, location.CredentialPairs{Devices: &c})
}

func storedCredentials(t *testing.T, owner *DB, keys model.Keys) storedPairs {
	t.Helper()
	ctx := context.Background()
	var api, apiWrapped, devices, devicesWrapped *string
	if err := owner.pool.QueryRow(ctx, "SELECT api_credentials, api_wrapped_credentials, devices_credentials, devices_wrapped_credentials FROM admin.storage_locations WHERE name = 'acme-eu'").Scan(&api, &apiWrapped, &devices, &devicesWrapped); err != nil {
		t.Fatal(err)
	}
	read := func(plain, wrapped *string) storedPair {
		var data []byte
		switch {
		case (plain == nil) == (wrapped == nil):
			t.Fatalf("plaintext stored = %v and wrapped stored = %v, want exactly one", plain != nil, wrapped != nil)
		case plain != nil:
			data = []byte(*plain)
		default:
			var err error
			if data, err = keys.Unwrap(ctx, *wrapped); err != nil {
				t.Fatal(err)
			}
		}
		var c location.Credentials
		if err := json.Unmarshal(data, &c); err != nil {
			t.Fatal(err)
		}
		return storedPair{wrapped != nil, c}
	}
	return storedPairs{read(api, apiWrapped), read(devices, devicesWrapped)}
}

func wantStored(t *testing.T, got, want storedPairs) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stored credentials = %+v, want %+v", got, want)
	}
}

func TestALocationsCredentialsAreWrappedWithAMasterKeyAndStoredAsTypedWithoutOne(t *testing.T) {
	masterKey, _ := transittest.NewKeys(t)
	tests := []struct {
		name string
		keys model.Keys
	}{
		{"with a master key", masterKey},
		{"without one", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owner, url := migratedDatabase(t)

			declare(t, url, tt.keys)

			wrapped := tt.keys != nil
			wantStored(t, storedCredentials(t, owner, masterKey), storedPairs{storedPair{wrapped, typedAPI}, storedPair{wrapped, typedDevices}})
		})
	}
}

func TestReplacingOneKeyPairStoresItAsTheAdminProcessNowDoesAndLeavesTheOtherUntouched(t *testing.T) {
	masterKey, _ := transittest.NewKeys(t)
	fresh := location.Credentials{AccessKeyID: "fresh-id", SecretAccessKey: "fresh-secret"}
	tests := []struct {
		name          string
		before, after model.Keys
	}{
		{"a master key added since", nil, masterKey},
		{"a master key removed since", masterKey, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			owner, url := migratedDatabase(t)
			declare(t, url, tt.before)

			replaceDevicesPair(t, url, tt.after, fresh)

			wantStored(t, storedCredentials(t, owner, masterKey), storedPairs{storedPair{tt.before != nil, typedAPI}, storedPair{tt.after != nil, fresh}})
		})
	}
}

func TestAKeyPairReplacedWhileTheOldOneIsBeingEncryptedIsKept(t *testing.T) {
	ctx := context.Background()
	masterKey, _ := transittest.NewKeys(t)
	owner, url := migratedDatabase(t)
	declare(t, url, nil)
	fresh := location.Credentials{AccessKeyID: "fresh-id", SecretAccessKey: "fresh-secret"}
	plaintext, err := owner.PlaintextLocations(ctx)
	if err != nil {
		t.Fatal(err)
	}
	replaceDevicesPair(t, url, nil, fresh)

	err = owner.WrapLocations(ctx, plaintext, masterKey.Wrap)

	if err != nil {
		t.Fatal(err)
	}
	wantStored(t, storedCredentials(t, owner, masterKey), storedPairs{storedPair{true, typedAPI}, storedPair{false, fresh}})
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
	wantStored(t, storedCredentials(t, owner, masterKey), storedPairs{storedPair{true, typedAPI}, storedPair{true, typedDevices}})
}
