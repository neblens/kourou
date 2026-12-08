package admin

import (
	"bytes"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/organisation"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func TestCreatedOrganisationIsListedWithNoCapOfItsOwn(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)

	res := admin.call(t, http.MethodGet, "/admin/organisations", nil)

	wantStatus(t, res, http.StatusOK)
	want := organisation.Organisation{ID: org.id, Name: org.name}
	for _, got := range decode[[]organisation.Organisation](t, res) {
		if got.ID == org.id {
			want.CreatedAt = got.CreatedAt
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("organisation = %+v, want %+v", got, want)
			}
			return
		}
	}
	t.Fatalf("organisations %s: want %s listed", res.body, org.id)
}

func TestFreeTextNamesAreAccepted(t *testing.T) {
	admin := newAdmin(t)
	tests := []struct {
		name  string
		value string
	}{
		{"one character", "a"},
		{"64 multibyte characters", strings.Repeat("é", 64)},
		{"inner spaces", "object detector"},
		{"path characters", "../detectors/v1"},
		{"accented capital", "Équipe Nord"},
		{"zero-width non-joiner", "شرکت\u200cما"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := admin.call(t, http.MethodPost, "/admin/organisations", map[string]string{"name": tt.value})

			wantStatus(t, res, http.StatusCreated)
			if got := decode[organisation.Organisation](t, res).Name; got != tt.value {
				t.Fatalf("name = %q, want %q", got, tt.value)
			}
		})
	}
}

func TestInvalidOrganisationNamesAreRefused(t *testing.T) {
	admin := newAdmin(t)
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
		{"bidi override", "acme\u202e"},
		{"zero-width space", "ac\u200bme"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := admin.call(t, http.MethodPost, "/admin/organisations", map[string]string{"name": tt.value})

			wantStatus(t, res, http.StatusBadRequest)
		})
	}
}

func TestMalformedAdminBodiesAreRefused(t *testing.T) {
	admin := newAdmin(t)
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
			res := admin.send(t, http.MethodPost, "/admin/organisations", strings.NewReader(tt.body))

			wantStatus(t, res, tt.status)
			if reason := decode[struct{ Error string }](t, res).Error; reason != tt.reason {
				t.Fatalf("reason = %q, want %q", reason, tt.reason)
			}
		})
	}
}

func TestRegisteredServiceAccountKeyIsShownOnlyOnce(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)

	res := admin.call(t, http.MethodGet, "/admin/organisations/"+org.id+"/service-accounts", nil)

	wantStatus(t, res, http.StatusOK)
	if !strings.HasPrefix(org.key, "kou_") || bytes.Contains(res.body, []byte(org.key)) || bytes.Contains(res.body, []byte(`"key"`)) {
		t.Fatalf("key %q, service accounts %s: want a kou_ key never listed", org.key, res.body)
	}
}

func TestRegisteredServiceAccountAnswersItsWholeShape(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)

	res := admin.call(t, http.MethodPost, "/admin/organisations/"+org.id+"/service-accounts", map[string]string{"name": "trainer"})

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
	admin := newAdmin(t)
	org := admin.newTenant(t)
	listPath := "/admin/organisations/" + org.id + "/service-accounts"
	before := decode[[]serviceaccount.ServiceAccount](t, admin.call(t, http.MethodGet, listPath, nil))
	wantStatus(t, admin.call(t, http.MethodDelete, listPath+"/"+before[0].ID, nil), http.StatusNoContent)

	after := decode[[]serviceaccount.ServiceAccount](t, admin.call(t, http.MethodGet, listPath, nil))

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
	admin := newAdmin(t)
	org := admin.newTenant(t)

	res := admin.call(t, http.MethodPost, "/admin/organisations", map[string]string{"name": org.name})

	wantStatus(t, res, http.StatusCreated)
}

func TestRegisteringAServiceAccountInAnUnknownOrganisationIsNotFound(t *testing.T) {
	admin := newAdmin(t)
	tests := []struct {
		name           string
		organisationID string
	}{
		{"unknown", uuid.NewV7().String()},
		{"malformed", "not-a-uuid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := admin.call(t, http.MethodPost, "/admin/organisations/"+tt.organisationID+"/service-accounts", map[string]string{"name": "pipeline"})

			wantStatus(t, res, http.StatusNotFound)
		})
	}
}

func TestPatchedCapAppliesToTheOrganisationUntilReset(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)
	capped := func(size int64) organisation.Organisation {
		return organisation.Organisation{ID: org.id, Name: org.name, MaxArchiveSize: &size}
	}
	tests := []struct {
		name  string
		patch map[string]any
		want  organisation.Organisation
	}{
		{"raised", map[string]any{"max_archive_size": 64 * mib}, capped(64 * mib)},
		{"left out", map[string]any{}, capped(64 * mib)},
		{"reset to the install default", map[string]any{"max_archive_size": nil}, organisation.Organisation{ID: org.id, Name: org.name}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := admin.call(t, http.MethodPatch, "/admin/organisations/"+org.id, tt.patch)

			wantStatus(t, res, http.StatusOK)
			got := decode[organisation.Organisation](t, res)
			tt.want.CreatedAt = got.CreatedAt
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("organisation = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestInvalidCapPatchesAreRefused(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)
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
			res := admin.call(t, http.MethodPatch, "/admin/organisations/"+org.id, tt.patch)

			wantStatus(t, res, http.StatusBadRequest)
			if reason := decode[struct{ Error string }](t, res).Error; reason != tt.reason {
				t.Fatalf("reason = %q, want %q", reason, tt.reason)
			}
		})
	}
}
