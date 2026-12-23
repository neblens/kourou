package admin

import (
	"context"
	"crypto/rand"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/neblens/kourou/core/domain/install"
	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/server/common/driver/keys/transit"
)

const (
	locationsPath    = "/admin/storage-locations"
	typedCredential  = "typed-credential"
	unreachableKeys  = "http://127.0.0.1:1/v1/kourou/transit"
	missingMasterKey = "ADMIN_MASTER_KEY_DRIVER"
)

func newLocationName() string { return "loc-" + strings.ToLower(rand.Text()) }

func keyPair() map[string]any {
	return map[string]any{"access_key_id": typedCredential, "secret_access_key": typedCredential}
}

func declaration(name string) map[string]any {
	return map[string]any{"name": name, "bucket": "acme-models", "api_credentials": keyPair(), "devices_credentials": keyPair()}
}

func with(body map[string]any, field string, value any) map[string]any {
	changed := maps.Clone(body)
	changed[field] = value
	return changed
}

func listedLocation(t *testing.T, a testAdmin, name string) bool {
	t.Helper()
	return slices.ContainsFunc(listAll[location.Location](t, a, locationsPath), func(l location.Location) bool { return l.Name == name })
}

func wantNoCredential(t *testing.T, res response) {
	t.Helper()
	if strings.Contains(string(res.body), typedCredential) {
		t.Fatalf("body = %s, want no credential", res.body)
	}
}

func TestAnInvalidLocationIsRefusedWithoutQuotingACredential(t *testing.T) {
	a := newAdmin(t)
	name := newLocationName()
	valid := declaration(name)
	tests := []struct {
		name string
		body map[string]any
	}{
		{"a name with a capital", with(valid, "name", "Acme")},
		{"a name starting with a sign", with(valid, "name", "-acme")},
		{"a name of 64 characters", with(valid, "name", strings.Repeat("a", 64))},
		{"the reserved name", with(valid, "name", "default")},
		{"no bucket", with(valid, "bucket", "")},
		{"a bucket with a control character", with(valid, "bucket", "acme\x00models")},
		{"an endpoint without a host", with(valid, "endpoint", "https://")},
		{"an endpoint of another scheme", with(valid, "endpoint", "ftp://s3.example")},
		{"an endpoint with user info", with(valid, "endpoint", "https://user:"+typedCredential+"@s3.example")},
		{"an endpoint with a query", with(valid, "endpoint", "https://s3.example?region=eu")},
		{"an endpoint with a fragment", with(valid, "endpoint", "https://s3.example#eu")},
		{"no services API key pair", with(valid, "api_credentials", nil)},
		{"no devices API key pair", with(valid, "devices_credentials", nil)},
		{"a key pair without its ID", with(valid, "api_credentials", map[string]any{"secret_access_key": typedCredential})},
		{"a key pair without its secret", with(valid, "devices_credentials", map[string]any{"access_key_id": typedCredential})},
		{"a key pair of the wrong shape", with(valid, "api_credentials", typedCredential)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := a.call(t, http.MethodPost, locationsPath, tt.body)

			wantStatus(t, res, http.StatusBadRequest)
			wantNoCredential(t, res)
		})
	}
	if listedLocation(t, a, name) {
		t.Fatal("a refused location is listed, want none stored")
	}
}

func TestReplacingCredentialsNeedsAKeyPairAndChangesNothingElse(t *testing.T) {
	a := newAdmin(t)
	name := declareLocation(t, a)
	tests := []struct {
		name  string
		patch map[string]any
	}{
		{"neither pair", map[string]any{}},
		{"an incomplete pair", map[string]any{"api_credentials": map[string]any{"access_key_id": typedCredential}}},
		{"a bucket", map[string]any{"bucket": "other", "api_credentials": keyPair()}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := a.call(t, http.MethodPatch, locationsPath+"/"+name, tt.patch)

			wantStatus(t, res, http.StatusBadRequest)
			wantNoCredential(t, res)
		})
	}
}

func TestALocationWithoutARegionIsInUSEast1(t *testing.T) {
	res := newAdmin(t).call(t, http.MethodPost, locationsPath, declaration(newLocationName()))

	wantStatus(t, res, http.StatusCreated)
	if got := decode[location.Location](t, res).Region; got != "us-east-1" {
		t.Fatalf("region = %q, want us-east-1", got)
	}
}

func TestATakenLocationNameConflicts(t *testing.T) {
	a := newAdmin(t)
	body := declaration(newLocationName())
	wantStatus(t, a.call(t, http.MethodPost, locationsPath, body), http.StatusCreated)

	res := a.call(t, http.MethodPost, locationsPath, body)

	wantStatus(t, res, http.StatusConflict)
}

func TestAnUnknownLocationIsNotFound(t *testing.T) {
	a := newAdmin(t)
	for _, name := range []string{newLocationName(), "Not-A-Name%00"} {
		patched := a.call(t, http.MethodPatch, locationsPath+"/"+name, map[string]any{"api_credentials": keyPair()})
		deleted := a.call(t, http.MethodDelete, locationsPath+"/"+name, nil)

		wantStatus(t, patched, http.StatusNotFound)
		wantStatus(t, deleted, http.StatusNotFound)
	}
}

func TestDeletingALocationHoldingFilesIsRefusedNamingTenOrganizationsAndCountingTheRest(t *testing.T) {
	a := newAdmin(t)
	name := declareLocation(t, a)
	named := make([]string, 11)
	for i := range named {
		org := a.newTenant(t)
		wantStatus(t, a.call(t, http.MethodPatch, "/admin/organizations/"+org.id, map[string]string{"storage_location": name}), http.StatusOK)
		declareUploadAt(t, name, org.id, 1)
		named[i] = org.name + " (" + org.id + ")"
	}
	slices.Sort(named)

	res := a.call(t, http.MethodDelete, locationsPath+"/"+name, nil)

	wantStatus(t, res, http.StatusConflict)
	list := strings.Join(named[:10], ", ") + " and 1 more organization"
	want := "storage location in use: it holds files of " + list + ": have them delete their builds and cancel their uploads, then retry once their files are removed; it is attached to " + list + ": attach them to another storage location or to default, then retry"
	if got := reasonOf(t, res); got != want {
		t.Fatalf("reason = %q, want %q", got, want)
	}
	if !listedLocation(t, a, name) {
		t.Fatal("the location is gone, want it kept")
	}
}

func TestCredentialsAreRefusedWhileTheAPIsEncryptAndTheAdminProcessDoesNot(t *testing.T) {
	a := newAdmin(t)
	declared, refused := newLocationName(), newLocationName()
	wantStatus(t, a.call(t, http.MethodPost, locationsPath, declaration(declared)), http.StatusCreated)
	me := install.Instance{Process: "api", Instance: uuid.NewV7().String(), Config: map[string]string{}, MasterKey: &install.Check{Healthy: true}}
	if err := testRecorder.Record(context.Background(), me); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testRecorder.Forget(context.Background(), me) })

	created := a.call(t, http.MethodPost, locationsPath, declaration(refused))
	patched := a.call(t, http.MethodPatch, locationsPath+"/"+declared, map[string]any{"devices_credentials": keyPair()})

	for _, res := range []response{created, patched} {
		wantStatus(t, res, http.StatusConflict)
		if !strings.Contains(string(res.body), missingMasterKey) {
			t.Fatalf("body = %s, want it to name %s", res.body, missingMasterKey)
		}
	}
	if listedLocation(t, a, refused) {
		t.Fatal("the refused location is listed, want none stored")
	}
}

func TestALocationIsNotStoredWhileTheKeyServiceIsUnreachable(t *testing.T) {
	p := newPKI(t)
	keys, err := transit.New(transit.Config{URL: unreachableKeys, Name: "kourou", Token: "token"})
	if err != nil {
		t.Fatal(err)
	}
	p.cfg.Keys = keys
	a := p.adminAs(t, startServer(t, p.cfg).URL, p.client)
	name := newLocationName()

	res := a.call(t, http.MethodPost, locationsPath, declaration(name))

	wantStatus(t, res, http.StatusInternalServerError)
	if listedLocation(t, a, name) {
		t.Fatal("the location is listed, want none stored in plaintext")
	}
}
