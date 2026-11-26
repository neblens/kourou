package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/domain/organisation"
	"github.com/neblens/kourou/domain/serviceaccount"
)

func getModels(t *testing.T, server *httptest.Server, authorization string) response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, server.URL+"/models", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", authorization)
	return send(t, req)
}

func TestClientRoutesRefuseMissingWrongAndAdminKeys(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	tests := []struct {
		name          string
		authorization string
	}{
		{"no key", ""},
		{"wrong key", "Bearer kou_" + strings.Repeat("0", 64)},
		{"admin key", "Bearer " + testAdminKey},
		{"key without the Bearer scheme", org.key},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := getModels(t, server, tt.authorization)

			if res.status != http.StatusUnauthorized || len(res.body) != 0 {
				t.Fatalf("answer = %d %q, want 401 with an empty body", res.status, res.body)
			}
		})
	}
}

func TestBearerSchemeIsCaseInsensitive(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)

	res := getModels(t, server, "bearer "+org.key)

	wantStatus(t, res, http.StatusOK)
}

func TestFreeTextNamesAreAccepted(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name  string
		value string
	}{
		{"one character", "a"},
		{"64 multibyte characters", strings.Repeat("é", 64)},
		{"inner spaces", "object detector"},
		{"path characters", "../detectors/v1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPost, server.URL+"/admin/organisations", testAdminKey, map[string]string{"name": tt.value})

			wantStatus(t, res, http.StatusCreated)
			if got := decode[organisation.Organisation](t, res).Name; got != tt.value {
				t.Fatalf("name = %q, want %q", got, tt.value)
			}
		})
	}
}

func TestInvalidOrganisationNamesAreRefused(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name  string
		value string
	}{
		{"empty", ""},
		{"over 64 characters", strings.Repeat("é", 65)},
		{"control character", "acme\n"},
		{"tab", "ac\tme"},
		{"delete character", "ac\x7fme"},
		{"blank", "   "},
		{"surrounding space", " acme"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPost, server.URL+"/admin/organisations", testAdminKey, map[string]string{"name": tt.value})

			wantStatus(t, res, http.StatusBadRequest)
		})
	}
}

func TestMalformedAdminBodiesAreRefused(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name   string
		body   string
		status int
		reason string
	}{
		{"unknown field", `{"name":"acme","x":1}`, http.StatusBadRequest, "invalid request: expected a JSON object with only the documented fields"},
		{"data after the JSON object", `{"name":"acme"}{"name":"other"}`, http.StatusBadRequest, "invalid request: data after the JSON object"},
		{"over 4 KiB", `{"name":"` + strings.Repeat("a", 5<<10) + `"}`, http.StatusRequestEntityTooLarge, "body larger than 4096 bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodPost, server.URL+"/admin/organisations", strings.NewReader(tt.body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+testAdminKey)

			res := send(t, req)

			wantStatus(t, res, tt.status)
			if reason := decode[struct{ Error string }](t, res).Error; reason != tt.reason {
				t.Fatalf("reason = %q, want %q", reason, tt.reason)
			}
		})
	}
}

func TestWithdrawnServiceAccountIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	serviceAccounts := decode[[]struct{ ID string }](t, call(t, http.MethodGet, server.URL+"/admin/organisations/"+org.id+"/service-accounts", testAdminKey, nil))
	wantStatus(t, call(t, http.MethodDelete, server.URL+"/admin/organisations/"+org.id+"/service-accounts/"+serviceAccounts[0].ID, testAdminKey, nil), http.StatusNoContent)

	res := call(t, http.MethodGet, server.URL+"/models", org.key, nil)

	if res.status != http.StatusUnauthorized || len(res.body) != 0 {
		t.Fatalf("answer = %d %q, want 401 with an empty body", res.status, res.body)
	}
}

func TestAdminRoutesRefuseServiceAccountKeys(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)

	res := call(t, http.MethodGet, server.URL+"/admin/organisations", org.key, nil)

	wantStatus(t, res, http.StatusUnauthorized)
}

func TestRegisteredServiceAccountKeyIsShownOnlyOnce(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)

	res := call(t, http.MethodGet, server.URL+"/admin/organisations/"+org.id+"/service-accounts", testAdminKey, nil)

	wantStatus(t, res, http.StatusOK)
	if !strings.HasPrefix(org.key, "kou_") || bytes.Contains(res.body, []byte(org.key)) || bytes.Contains(res.body, []byte(`"key"`)) {
		t.Fatalf("key %q, service accounts %s: want a kou_ key never listed", org.key, res.body)
	}
}

func TestRegisteredServiceAccountAnswersItsWholeShape(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)

	res := call(t, http.MethodPost, server.URL+"/admin/organisations/"+org.id+"/service-accounts", testAdminKey, map[string]string{"name": "trainer"})

	wantStatus(t, res, http.StatusCreated)
	got := decode[map[string]any](t, res)
	id, _ := got["id"].(string)
	createdAt, _ := got["created_at"].(string)
	key, _ := got["key"].(string)
	want := map[string]any{"id": id, "name": "trainer", "created_at": createdAt, "withdrawn_at": nil, "key": key}
	_, idErr := uuid.Parse(id)
	_, timeErr := time.Parse(time.RFC3339Nano, createdAt)
	if !reflect.DeepEqual(got, want) || idErr != nil || timeErr != nil || !strings.HasPrefix(key, "kou_") {
		t.Fatalf("service account = %v, want a UUID id, the name sent, a creation time, a null withdrawn_at and a kou_ key", got)
	}
}

func TestWithdrawnServiceAccountIsListedAsWithdrawn(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	listURL := server.URL + "/admin/organisations/" + org.id + "/service-accounts"
	before := decode[[]serviceaccount.ServiceAccount](t, call(t, http.MethodGet, listURL, testAdminKey, nil))
	wantStatus(t, call(t, http.MethodDelete, listURL+"/"+before[0].ID, testAdminKey, nil), http.StatusNoContent)

	after := decode[[]serviceaccount.ServiceAccount](t, call(t, http.MethodGet, listURL, testAdminKey, nil))

	if len(after) != 1 || after[0].WithdrawnAt == nil {
		t.Fatalf("service accounts = %+v, want the one withdrawn with a withdrawn_at", after)
	}
	want := before[0]
	want.WithdrawnAt = after[0].WithdrawnAt
	if !reflect.DeepEqual(after, []serviceaccount.ServiceAccount{want}) {
		t.Fatalf("service accounts = %+v, want [%+v]", after, want)
	}
}

func TestDuplicateOrganisationNameIsAccepted(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)

	res := call(t, http.MethodPost, server.URL+"/admin/organisations", testAdminKey, map[string]string{"name": org.name})

	wantStatus(t, res, http.StatusCreated)
}

func TestRegisteringAServiceAccountInAnUnknownOrganisationIsNotFound(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name           string
		organisationID string
	}{
		{"unknown", uuid.NewV7().String()},
		{"malformed", "not-a-uuid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPost, server.URL+"/admin/organisations/"+tt.organisationID+"/service-accounts", testAdminKey, map[string]string{"name": "pipeline"})

			wantStatus(t, res, http.StatusNotFound)
		})
	}
}

func TestPatchedCapAppliesToTheOrganisationUntilReset(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	orgURL := server.URL + "/admin/organisations/" + org.id
	overDefault := startRequest("v1", newArchive())
	overDefault["size"] = testMaxArchiveSize + 1
	start := func() int {
		return call(t, http.MethodPost, server.URL+"/models/"+modelID+"/versions", org.key, overDefault).status
	}
	capped := func(size int64) organisation.Organisation {
		return organisation.Organisation{ID: org.id, Name: org.name, MaxArchiveSize: &size}
	}
	tests := []struct {
		name  string
		patch map[string]any
		want  organisation.Organisation
		start int
	}{
		{"raised", map[string]any{"max_archive_size": 64 * mib}, capped(64 * mib), http.StatusCreated},
		{"reset to the install default", map[string]any{"max_archive_size": nil}, capped(testMaxArchiveSize), http.StatusRequestEntityTooLarge},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPatch, orgURL, testAdminKey, tt.patch)

			wantStatus(t, res, http.StatusOK)
			got := decode[organisation.Organisation](t, res)
			tt.want.CreatedAt = got.CreatedAt
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("organisation = %+v, want %+v", got, tt.want)
			}
			if status := start(); status != tt.start {
				t.Fatalf("upload over the default cap = %d, want %d", status, tt.start)
			}
		})
	}
}

func TestInvalidCapPatchesAreRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	tests := []struct {
		name   string
		patch  map[string]any
		reason string
	}{
		{"under 1 MiB", map[string]any{"max_archive_size": mib - 1}, "max_archive_size: invalid cap: must be 1048576 to 53681722490880 bytes"},
		{"over 9,999 × 5 GiB", map[string]any{"max_archive_size": 9_999*(5<<30) + 1}, "max_archive_size: invalid cap: must be 1048576 to 53681722490880 bytes"},
		{"unknown field", map[string]any{"x": 1}, "invalid request: expected a JSON object with only the documented fields"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPatch, server.URL+"/admin/organisations/"+org.id, testAdminKey, tt.patch)

			wantStatus(t, res, http.StatusBadRequest)
			if reason := decode[struct{ Error string }](t, res).Error; reason != tt.reason {
				t.Fatalf("reason = %q, want %q", reason, tt.reason)
			}
		})
	}
}

func TestEveryCreatedIDIsAUUIDv7(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	serviceAccounts := decode[[]serviceaccount.ServiceAccount](t, call(t, http.MethodGet, server.URL+"/admin/organisations/"+org.id+"/service-accounts", testAdminKey, nil))

	ids := map[string]string{"organisation": org.id, "service account": serviceAccounts[0].ID, "model": modelID, "version": upload(t, server, org.key, modelID, "v1", newArchive()).ID}

	var notV7 []string
	for kind, id := range ids {
		if u, err := uuid.Parse(id); err != nil || u[6]>>4 != 7 {
			notV7 = append(notV7, kind+" "+id)
		}
	}
	if len(notV7) > 0 {
		t.Fatalf("IDs not UUID v7: %v", notV7)
	}
}
