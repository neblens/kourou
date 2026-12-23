package admin

import (
	"bytes"
	"math"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func wantListed(t *testing.T, admin testAdmin, want organization.Organization) {
	t.Helper()
	all := listAll[organization.Organization](t, admin, "/admin/organizations")
	for _, got := range all {
		if got.ID == want.ID {
			want.CreatedAt = got.CreatedAt
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("organization = %+v, want %+v", got, want)
			}
			return
		}
	}
	t.Fatalf("organizations %+v: want %s listed", all, want.ID)
}

func declareUpload(t *testing.T, orgID string, size int64) model.FileRef {
	t.Helper()
	return declareUploadAt(t, model.DefaultLocation, orgID, size)
}

func declareUploadAt(t *testing.T, location, orgID string, size int64) model.FileRef {
	t.Helper()
	ctx, name := t.Context(), uuid.NewV7().String()
	m, err := testModels.CreateModel(ctx, orgID, name, name, []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32"}}}, nil, model.Idempotency{})
	if err != nil {
		t.Fatal(err)
	}
	v, err := testModels.CreateVersion(ctx, orgID, m.ID, model.Version{ID: uuid.NewV7().String(), Name: "v1"}, model.Idempotency{})
	if err != nil {
		t.Fatal(err)
	}
	b := model.Build{ID: uuid.NewV7().String(), Runtime: "onnxruntime", Quantization: "fp32", SHA256: "build", Location: location}
	f := model.FileRef{ModelID: m.ID, VersionID: v.ID, BuildID: b.ID}
	u := model.Upload{Size: size, Object: uuid.NewV7().String(), StorageUploadID: "storage-upload"}
	if err := testModels.CreateBuild(ctx, orgID, f, b, time.Now().Add(time.Hour), u, organization.Unlimited, model.Idempotency{}); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestListedOrganizationShowsItsStorageLimitAndUsedStorage(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)
	wantStatus(t, admin.call(t, http.MethodPatch, "/admin/organizations/"+org.id, map[string]any{"storage_limit": 10 << 30}), http.StatusOK)
	declareUpload(t, org.id, 1234)

	wantListed(t, admin, organization.Organization{ID: org.id, Name: org.name, StorageLimit: 10 << 30, DownloadLimit: organization.Unlimited, UsedStorage: 1234, RateLimits: map[string]organization.Rate{}, NotificationRetries: 14, StorageLocation: "default"})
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
		{"zero-width non-joiner", "شرکت\u200cما"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := admin.call(t, http.MethodPost, "/admin/organizations", map[string]string{"name": tt.value})

			wantStatus(t, res, http.StatusCreated)
			if got := decode[organization.Organization](t, res).Name; got != tt.value {
				t.Fatalf("name = %q, want %q", got, tt.value)
			}
		})
	}
}

func TestInvalidOrganizationNamesAreRefused(t *testing.T) {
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
			res := admin.call(t, http.MethodPost, "/admin/organizations", map[string]string{"name": tt.value})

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
			res := admin.send(t, http.MethodPost, "/admin/organizations", strings.NewReader(tt.body))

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

	res := admin.call(t, http.MethodGet, "/admin/organizations/"+org.id+"/service-accounts", nil)

	wantStatus(t, res, http.StatusOK)
	if !strings.HasPrefix(org.key, "kou_") || bytes.Contains(res.body, []byte(org.key)) || bytes.Contains(res.body, []byte(`"key"`)) {
		t.Fatalf("key %q, service accounts %s: want a kou_ key never listed", org.key, res.body)
	}
}

func TestRegisteredServiceAccountAnswersItsWholeShape(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)

	res := admin.call(t, http.MethodPost, "/admin/organizations/"+org.id+"/service-accounts", map[string]string{"name": "trainer"})

	wantStatus(t, res, http.StatusCreated)
	got := decode[map[string]any](t, res)
	id, _ := got["id"].(string)
	createdAt, _ := got["created_at"].(string)
	key, _ := got["key"].(string)
	want := map[string]any{"id": id, "name": "trainer", "created_at": createdAt, "withdrawn_at": nil, "previous_key_expires_at": nil, "key": key}
	_, idErr := uuid.Parse(id)
	_, timeErr := time.Parse(time.RFC3339Nano, createdAt)
	if !reflect.DeepEqual(got, want) || idErr != nil || timeErr != nil || !strings.HasPrefix(key, "kou_") {
		t.Fatalf("service account = %v, want a UUID id, the name sent, a creation time, a null withdrawn_at and previous_key_expires_at and a kou_ key", got)
	}
}

func TestWithdrawnServiceAccountIsListedAsWithdrawn(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)
	listPath := "/admin/organizations/" + org.id + "/service-accounts"
	before := listAll[serviceaccount.ServiceAccount](t, admin, listPath)
	wantStatus(t, admin.call(t, http.MethodDelete, listPath+"/"+before[0].ID, nil), http.StatusNoContent)

	after := listAll[serviceaccount.ServiceAccount](t, admin, listPath)

	if len(after) != 1 || after[0].WithdrawnAt == nil {
		t.Fatalf("service accounts = %+v, want the one withdrawn with a withdrawn_at", after)
	}
	want := before[0]
	want.WithdrawnAt = after[0].WithdrawnAt
	if !reflect.DeepEqual(after, []serviceaccount.ServiceAccount{want}) {
		t.Fatalf("service accounts = %+v, want [%+v]", after, want)
	}
}

func TestDuplicateOrganizationNameIsAccepted(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)

	res := admin.call(t, http.MethodPost, "/admin/organizations", map[string]string{"name": org.name})

	wantStatus(t, res, http.StatusCreated)
}

func TestRegisteringAServiceAccountInAnUnknownOrganizationIsNotFound(t *testing.T) {
	admin := newAdmin(t)
	tests := []struct {
		name           string
		organizationID string
	}{
		{"unknown", uuid.NewV7().String()},
		{"malformed", "not-a-uuid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := admin.call(t, http.MethodPost, "/admin/organizations/"+tt.organizationID+"/service-accounts", map[string]string{"name": "pipeline"})

			wantStatus(t, res, http.StatusNotFound)
		})
	}
}

func TestPatchedSettingsApplyToTheOrganizationUntilReset(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)
	raised := int64(64 * mib)
	want := func(maxFileSize *int64, limit, downloadLimit int64) organization.Organization {
		return organization.Organization{ID: org.id, Name: org.name, MaxFileSize: maxFileSize, StorageLimit: limit, DownloadLimit: downloadLimit, RateLimits: map[string]organization.Rate{}, NotificationRetries: 14, StorageLocation: "default"}
	}
	unlimited := organization.Unlimited
	uncapped := want(nil, unlimited, unlimited)
	uncapped.MaxPendingNotifications = new(math.MaxInt64)
	smallestReplay := want(nil, unlimited, unlimited)
	smallestReplay.MaxReplayNotifications = new(1)
	tests := []struct {
		name  string
		patch map[string]any
		want  organization.Organization
	}{
		{"cap raised", map[string]any{"max_file_size": raised}, want(&raised, unlimited, unlimited)},
		{"storage limit set", map[string]any{"storage_limit": 10 << 30}, want(&raised, 10<<30, unlimited)},
		{"download limit set", map[string]any{"download_limit": 5 << 30}, want(&raised, 10<<30, 5<<30)},
		{"left out", map[string]any{}, want(&raised, 10<<30, 5<<30)},
		{"cap reset to the install default and limits at zero", map[string]any{"max_file_size": nil, "storage_limit": 0, "download_limit": 0}, want(nil, 0, 0)},
		{"limits reset to unlimited", map[string]any{"storage_limit": -1, "download_limit": -1}, want(nil, unlimited, unlimited)},
		{"pending notifications cap set with no maximum", map[string]any{"max_pending_notifications": math.MaxInt64}, uncapped},
		{"pending notifications cap reset to the install default", map[string]any{"max_pending_notifications": nil}, want(nil, unlimited, unlimited)},
		{"replay batch lowered to 1", map[string]any{"max_replay_notifications": 1}, smallestReplay},
		{"replay batch reset to the default", map[string]any{"max_replay_notifications": nil}, want(nil, unlimited, unlimited)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := admin.call(t, http.MethodPatch, "/admin/organizations/"+org.id, tt.patch)

			wantStatus(t, res, http.StatusOK)
			got := decode[organization.Organization](t, res)
			tt.want.CreatedAt = got.CreatedAt
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("organization = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func rateLimitsOf(t *testing.T, res response) map[string]any {
	t.Helper()
	wantStatus(t, res, http.StatusOK)
	limits, _ := decode[map[string]any](t, res)["rate_limits"].(map[string]any)
	return limits
}

func TestPatchedRateLimitsSetAndClearTheirFamiliesAndKeepTheOthers(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)
	tests := []struct {
		name  string
		patch map[string]any
		want  map[string]any
	}{
		{"read and write set", map[string]any{"rate_limits": map[string]string{"read": "100/m", "write": "300/5m"}}, map[string]any{"read": "100/m", "write": "300/5m"}},
		{"write cleared, read kept", map[string]any{"rate_limits": map[string]string{"write": "off"}}, map[string]any{"read": "100/m"}},
		{"off on a family never set", map[string]any{"rate_limits": map[string]string{"chunk": "off"}}, map[string]any{"read": "100/m"}},
		{"left out", map[string]any{"storage_limit": 0}, map[string]any{"read": "100/m"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			patched := rateLimitsOf(t, admin.call(t, http.MethodPatch, "/admin/organizations/"+org.id, tt.patch))
			read := rateLimitsOf(t, admin.call(t, http.MethodGet, "/admin/organizations/"+org.id, nil))

			wantEqual(t, []map[string]any{patched, read}, []map[string]any{tt.want, tt.want})
		})
	}
}

func TestInvalidRateLimitsAreRefusedNamingTheFamilyAndChangeNothing(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)
	before := decode[organization.Organization](t, admin.call(t, http.MethodGet, "/admin/organizations/"+org.id, nil))
	const malformed = "invalid request: rate_limits.write must be a rate such as 100/m, or off"
	tests := []struct {
		name   string
		family string
		value  string
		reason string
	}{
		{"unknown family", "daily", "100/m", "invalid request: rate_limits.daily: want one of read, write, transfer, link, chunk"},
		{"malformed rate", "write", "100/d", malformed},
		{"empty string", "write", "", malformed},
		{"zero count", "write", "0/m", malformed},
		{"count over the column", "write", "2147483648/h", malformed},
		{"period over the column", "write", "1/2147483648s", malformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := admin.call(t, http.MethodPatch, "/admin/organizations/"+org.id, map[string]any{"storage_limit": 0, "rate_limits": map[string]string{"read": "100/m", tt.family: tt.value}})

			wantStatus(t, res, http.StatusBadRequest)
			if reason := decode[struct{ Error string }](t, res).Error; reason != tt.reason {
				t.Fatalf("reason = %q, want %q", reason, tt.reason)
			}
			wantEqual(t, decode[organization.Organization](t, admin.call(t, http.MethodGet, "/admin/organizations/"+org.id, nil)), before)
		})
	}
}

func TestInvalidOrganizationPatchesAreRefused(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)
	tests := []struct {
		name   string
		patch  map[string]any
		reason string
	}{
		{"cap under 1 MiB", map[string]any{"max_file_size": mib - 1}, "max_file_size: invalid cap: must be 1048576 to 42945377992704 bytes"},
		{"cap over 9,999 × 4 GiB", map[string]any{"max_file_size": 9_999*(4<<30) + 1}, "max_file_size: invalid cap: must be 1048576 to 42945377992704 bytes"},
		{"storage limit below unlimited", map[string]any{"storage_limit": -2}, "storage_limit: invalid limit: must be -1 for unlimited or at least 0 bytes"},
		{"storage limit not a number", map[string]any{"storage_limit": "10GB"}, "invalid request: storage_limit must be a number of bytes, or -1 for unlimited"},
		{"download limit below unlimited", map[string]any{"download_limit": -2}, "download_limit: invalid limit: must be -1 for unlimited or at least 0 bytes"},
		{"download limit not a number", map[string]any{"download_limit": "10GB"}, "invalid request: download_limit must be a number of bytes, or -1 for unlimited"},
		{"pending notifications cap under 100", map[string]any{"max_pending_notifications": 99}, "max_pending_notifications: invalid cap: must be at least 100 pending notifications"},
		{"pending notifications cap not a whole number", map[string]any{"max_pending_notifications": 150.5}, "invalid request: max_pending_notifications must be a whole number of at least 100"},
		{"replay batch under 1", map[string]any{"max_replay_notifications": 0}, "max_replay_notifications: invalid cap: must be at least 1 notification per replay"},
		{"unknown field", map[string]any{"x": 1}, "invalid request: expected a JSON object with only the documented fields"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := admin.call(t, http.MethodPatch, "/admin/organizations/"+org.id, tt.patch)

			wantStatus(t, res, http.StatusBadRequest)
			if reason := decode[struct{ Error string }](t, res).Error; reason != tt.reason {
				t.Fatalf("reason = %q, want %q", reason, tt.reason)
			}
		})
	}
}

func addDownloads(t *testing.T, orgID string, month time.Time, n int64) {
	t.Helper()
	if err := testDownloads.AddDownloadedBytes(t.Context(), map[model.MonthlyDownload]int64{{OrganizationID: orgID, Month: month}: n}); err != nil {
		t.Fatal(err)
	}
}

func usageOf(t *testing.T, admin testAdmin, path string) organization.Usage {
	t.Helper()
	res := admin.call(t, http.MethodGet, path, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[organization.Usage](t, res)
}

func TestOrganizationUsageShowsTheMonthDownloadsAndLimit(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)
	wantStatus(t, admin.call(t, http.MethodPatch, "/admin/organizations/"+org.id, map[string]any{"download_limit": 5 << 30}), http.StatusOK)
	month := organization.MonthOf(time.Now())
	addDownloads(t, org.id, month, 1234)
	addDownloads(t, org.id, time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), 4321)
	tests := []struct {
		name       string
		query      string
		month      string
		downloaded int64
	}{
		{"current month when none is asked", "", month.Format("2006-01"), 1234},
		{"past month", "?month=2026-01", "2026-01", 4321},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := usageOf(t, admin, "/admin/organizations/"+org.id+"/usage"+tt.query)

			want := organization.Usage{OrganizationID: org.id, Name: org.name, Month: tt.month, DownloadedBytes: tt.downloaded, DownloadLimit: 5 << 30}
			if got != want {
				t.Fatalf("usage = %+v, want %+v", got, want)
			}
		})
	}
}

func TestEveryOrganizationUsageListsEachWithZerosWithoutActivity(t *testing.T) {
	admin := newAdmin(t)
	active, idle := admin.newTenant(t), admin.newTenant(t)
	addDownloads(t, active.id, time.Date(2026, time.February, 1, 0, 0, 0, 0, time.UTC), 99)

	res := admin.call(t, http.MethodGet, "/admin/usage?month=2026-02", nil)

	wantStatus(t, res, http.StatusOK)
	var got []organization.Usage
	for _, u := range decode[[]organization.Usage](t, res) {
		if u.OrganizationID == active.id || u.OrganizationID == idle.id {
			got = append(got, u)
		}
	}
	want := []organization.Usage{
		{OrganizationID: active.id, Name: active.name, Month: "2026-02", DownloadedBytes: 99, DownloadLimit: organization.Unlimited},
		{OrganizationID: idle.id, Name: idle.name, Month: "2026-02", DownloadedBytes: 0, DownloadLimit: organization.Unlimited},
	}
	slices.SortFunc(want, func(a, b organization.Usage) int { return strings.Compare(a.Name, b.Name) })
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("usage = %+v, want %+v", got, want)
	}
}

func TestReadingAnUnknownOrganizationOrItsUsageIsNotFound(t *testing.T) {
	admin := newAdmin(t)
	tests := []struct {
		name           string
		organizationID string
	}{
		{"unknown", uuid.NewV7().String()},
		{"malformed", "not-a-uuid"},
	}
	for _, tt := range tests {
		for _, suffix := range []string{"", "/usage"} {
			t.Run(tt.name+suffix, func(t *testing.T) {
				res := admin.call(t, http.MethodGet, "/admin/organizations/"+tt.organizationID+suffix, nil)

				wantStatus(t, res, http.StatusNotFound)
			})
		}
	}
}

func TestMalformedUsageMonthsAreRefused(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)
	tests := []struct {
		name string
		path string
	}{
		{"not a date", "/admin/organizations/" + org.id + "/usage?month=abc"},
		{"every organization", "/admin/usage?month=abc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := admin.call(t, http.MethodGet, tt.path, nil)

			wantStatus(t, res, http.StatusBadRequest)
			if reason := decode[struct{ Error string }](t, res).Error; reason != "invalid month: must be YYYY-MM" {
				t.Fatalf("reason = %q, want the YYYY-MM format named", reason)
			}
		})
	}
}

func accountsPath(org tenant) string {
	return "/admin/organizations/" + org.id + "/service-accounts"
}

func onlyAccount(t *testing.T, admin testAdmin, org tenant) serviceaccount.ServiceAccount {
	t.Helper()
	list := listAll[serviceaccount.ServiceAccount](t, admin, accountsPath(org))
	if len(list) != 1 {
		t.Fatalf("service accounts = %+v, want one", list)
	}
	return list[0]
}

func TestRotatingWithNoBodyKeepsTheAccountAndLetsTheOldKeyWorkForAnHour(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)
	before := onlyAccount(t, admin, org)

	res := admin.send(t, http.MethodPost, accountsPath(org)+"/"+before.ID+"/key", nil)

	wantStatus(t, res, http.StatusOK)
	got := decode[serviceaccount.Registered](t, res)
	if got.PreviousKeyExpiresAt == nil || time.Until(*got.PreviousKeyExpiresAt).Round(time.Minute) != time.Hour {
		t.Fatalf("previous_key_expires_at = %v, want about an hour away", got.PreviousKeyExpiresAt)
	}
	want := serviceaccount.Registered{ServiceAccount: before, Key: got.Key}
	want.PreviousKeyExpiresAt = got.PreviousKeyExpiresAt
	if !reflect.DeepEqual(got, want) || !serviceaccount.ValidKey(got.Key) || got.Key == org.key {
		t.Fatalf("rotated = %+v, want %+v with a new kou_ key", got, want)
	}
	wantEqual(t, onlyAccount(t, admin, org), got.ServiceAccount)
}

func TestGraceOutsideZeroToSevenDaysIsRefused(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)

	res := admin.call(t, http.MethodPost, accountsPath(org)+"/"+onlyAccount(t, admin, org).ID+"/key", map[string]int64{"grace": -1})

	wantStatus(t, res, http.StatusBadRequest)
	if reason := decode[struct{ Error string }](t, res).Error; reason != "invalid grace: must be 0 to 604800 seconds" {
		t.Fatalf("reason = %q, want the grace range", reason)
	}
}

func TestRotatingAnUnknownAccountIsNotFound(t *testing.T) {
	admin := newAdmin(t)
	org := admin.newTenant(t)
	active := admin.newTenant(t)
	tests := []struct {
		name string
		path string
	}{
		{"unknown account", accountsPath(org) + "/" + uuid.NewV7().String()},
		{"unknown organization", "/admin/organizations/" + uuid.NewV7().String() + "/service-accounts/" + onlyAccount(t, admin, active).ID},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := admin.call(t, http.MethodPost, tt.path+"/key", nil)

			wantStatus(t, res, http.StatusNotFound)
		})
	}
}
