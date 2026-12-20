package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
)

func tagLimitURL(server *httptest.Server, key, value string) string {
	return server.URL + "/v1/tags/" + url.PathEscape(key) + "/" + url.PathEscape(value)
}

func setTagLimit(t *testing.T, server *httptest.Server, apiKey, key, value string, limit int64) {
	t.Helper()
	setTagLimits(t, server, apiKey, key, value, map[string]int64{"storage_limit": limit})
}

func setTagLimits(t *testing.T, server *httptest.Server, apiKey, key, value string, limits map[string]int64) {
	t.Helper()
	wantStatus(t, call(t, http.MethodPatch, tagLimitURL(server, key, value), apiKey, limits), http.StatusNoContent)
}

func nextVersion(t *testing.T, server *httptest.Server, org tenant, tg target) target {
	t.Helper()
	return buildTarget(server, org, tg.modelID, createVersion(t, server, org.key, tg.modelID, uniqueName()).ID)
}

func wantTagRefusal(t *testing.T, res response, tag string, limit, left int64) {
	t.Helper()
	wantRefusal(t, res, http.StatusRequestEntityTooLarge, fmt.Sprintf("not enough storage: tag %s has a storage limit of %d bytes, %d left", tag, limit, left))
}

func TestDeclaredSizeOverATagsRemainingStorageIsRefusedNamingTheTag(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	setTag(t, server, org.key, tg.modelID, "project", "acme")
	setTagLimit(t, server, org.key, "project", "acme", 3000)
	wantStatus(t, startSized(t, tg, org.key, 2000), http.StatusCreated)

	refused := startSized(t, nextVersion(t, server, org, tg), org.key, 2000)
	accepted := startSized(t, nextVersion(t, server, org, tg), org.key, 500)

	wantTagRefusal(t, refused, "project=acme", 3000, 1000)
	wantStatus(t, accepted, http.StatusCreated)
}

func TestUploadIsRefusedNamingTheTagWhoseLimitItWouldExceed(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	setTagLimit(t, server, org.key, "project", "acme", 10000)
	setTagLimit(t, server, org.key, "site", "lyon", 1000)
	setTag(t, server, org.key, tg.modelID, "project", "acme")
	setTag(t, server, org.key, tg.modelID, "site", "lyon")

	res := startSized(t, tg, org.key, 2000)

	wantTagRefusal(t, res, "site=lyon", 1000, 1000)
}

func TestTagLimitLoweredBelowItsTotalRefusesTheNextUploadUntilLifted(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	setTag(t, server, org.key, tg.modelID, "project", "acme")
	setTagLimit(t, server, org.key, "project", "acme", 3000)
	wantStatus(t, startSized(t, tg, org.key, 2000), http.StatusCreated)
	setTagLimit(t, server, org.key, "project", "acme", 1000)

	refused := startSized(t, nextVersion(t, server, org, tg), org.key, 1)
	setTagLimit(t, server, org.key, "project", "acme", -1)
	accepted := startSized(t, nextVersion(t, server, org, tg), org.key, 1)

	wantTagRefusal(t, refused, "project=acme", 1000, 0)
	wantStatus(t, accepted, http.StatusCreated)
	if got := tagStorage(t, server, org.key, "project", "acme").UsedStorage; got != 2001 {
		t.Fatalf("used storage = %d, want 2001 with nothing deleted", got)
	}
}

func TestTagStorageShowsItsLimitAndRemainingEvenBeforeAnyModelCarriesIt(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	setTagLimit(t, server, org.key, "project", "acme", 3000)

	empty := tagStorage(t, server, org.key, "project", "acme")
	a := newModel(t, server, org.key, "a")
	archive := newArchive()
	storeBuild(t, server, org, a, archive)
	setTag(t, server, org.key, a, "project", "acme")
	carried := tagStorage(t, server, org.key, "project", "acme")

	wantEmpty := model.TagStorage{Key: "project", Value: "acme", StorageLimit: 3000, RemainingStorage: 3000, DownloadLimit: organization.Unlimited, Models: []model.ModelUsage{}, Downloads: noDownloads()}
	wantCarried := model.TagStorage{Key: "project", Value: "acme", UsedStorage: sizeOf(archive), StorageLimit: 3000, RemainingStorage: 3000 - sizeOf(archive), DownloadLimit: organization.Unlimited, Models: []model.ModelUsage{{ID: a, Name: "a", UsedStorage: sizeOf(archive)}}, Downloads: noDownloads()}
	if !reflect.DeepEqual(empty, wantEmpty) || !reflect.DeepEqual(carried, wantCarried) {
		t.Fatalf("tag storage = %+v then %+v, want %+v then %+v", empty, carried, wantEmpty, wantCarried)
	}
}

func TestKeyStorageShowsEachValuesLimitEvenOnceNoModelCarriesIt(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a := newModel(t, server, org.key, "a")
	setTag(t, server, org.key, a, "project", "acme")
	setTagLimit(t, server, org.key, "project", "old", 0)
	setTagLimits(t, server, org.key, "project", "capped", map[string]int64{"download_limit": 500})

	got := keyStorage(t, server, org.key, "project")

	want := model.KeyStorage{Key: "project", Values: []model.TagUsage{
		{Value: "acme", StorageLimit: organization.Unlimited, DownloadLimit: organization.Unlimited, Downloads: noDownloads()},
		{Value: "capped", StorageLimit: organization.Unlimited, DownloadLimit: 500, Downloads: noDownloads()},
		{Value: "old", StorageLimit: 0, DownloadLimit: organization.Unlimited, Downloads: noDownloads()},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("key storage = %+v, want %+v", got, want)
	}
}

func TestAnotherOrganizationsTagLimitNeverRefusesThisOrganizationsUpload(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t), newTenant(t)
	setTagLimit(t, server, other.key, "project", "acme", 0)
	tg := newTarget(t, server, owner)
	setTag(t, server, owner.key, tg.modelID, "project", "acme")

	res := startSized(t, tg, owner.key, 1000)

	wantStatus(t, res, http.StatusCreated)
}

func TestAnotherOrganizationSettingTheSameTagsLimitsLeavesThisOrganizationsUnchanged(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t), newTenant(t)
	setTagLimits(t, server, owner.key, "project", "acme", map[string]int64{"storage_limit": 3000, "download_limit": 500})

	setTagLimits(t, server, other.key, "project", "acme", map[string]int64{"storage_limit": 0, "download_limit": 0})

	got := tagStorage(t, server, owner.key, "project", "acme")
	want := model.TagStorage{Key: "project", Value: "acme", StorageLimit: 3000, RemainingStorage: 3000, DownloadLimit: 500, Models: []model.ModelUsage{}, Downloads: noDownloads()}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tag storage = %+v, want %+v", got, want)
	}
}

func TestInvalidTagLimitRequestsAreRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	shape := "invalid request: storage_limit must be a number of bytes, or -1 for unlimited"
	tests := []struct {
		name   string
		key    string
		value  string
		body   any
		reason string
	}{
		{"invalid key", "Project", "acme", map[string]int64{"storage_limit": 1}, "invalid tag: key must be 1 to 63 characters of a-z, 0-9, '.', '_' or '-', starting with a letter or digit"},
		{"invalid value", "project", " acme", map[string]int64{"storage_limit": 1}, "invalid tag: value must be 1 to 255 characters other than '.' or '..', with no control character, bidi control, zero-width space or surrounding space"},
		{"limit under -1", "project", "acme", map[string]int64{"storage_limit": -2}, "storage_limit: invalid limit: must be -1 for unlimited or at least 0 bytes"},
		{"download limit under -1", "project", "acme", map[string]int64{"storage_limit": 1, "download_limit": -2}, "download_limit: invalid limit: must be -1 for unlimited or at least 0 bytes"},
		{"limit not a number", "project", "acme", map[string]string{"storage_limit": "lots"}, shape},
		{"null limit", "project", "acme", map[string]any{"storage_limit": nil}, shape},
		{"neither limit", "project", "acme", map[string]any{}, "invalid request: set storage_limit, download_limit or both"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPatch, tagLimitURL(server, tt.key, tt.value), org.key, tt.body)

			wantRefusal(t, res, http.StatusBadRequest, tt.reason)
		})
	}
}

func TestEachTagLimitIsSetAloneLeavingTheOther(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	setTagLimits(t, server, org.key, "project", "acme", map[string]int64{"storage_limit": 3000})
	setTagLimits(t, server, org.key, "project", "acme", map[string]int64{"download_limit": 500})

	both := tagStorage(t, server, org.key, "project", "acme")
	setTagLimits(t, server, org.key, "project", "acme", map[string]int64{"storage_limit": -1})
	downloadOnly := tagStorage(t, server, org.key, "project", "acme")

	wantBoth := model.TagStorage{Key: "project", Value: "acme", StorageLimit: 3000, RemainingStorage: 3000, DownloadLimit: 500, Models: []model.ModelUsage{}, Downloads: noDownloads()}
	wantDownloadOnly := model.TagStorage{Key: "project", Value: "acme", StorageLimit: organization.Unlimited, RemainingStorage: organization.Unlimited, DownloadLimit: 500, Models: []model.ModelUsage{}, Downloads: noDownloads()}
	if !reflect.DeepEqual(both, wantBoth) || !reflect.DeepEqual(downloadOnly, wantDownloadOnly) {
		t.Fatalf("tag storage = %+v then %+v, want %+v then %+v", both, downloadOnly, wantBoth, wantDownloadOnly)
	}
}

func TestATagWithOnlyADownloadLimitDoesNotLimitUploads(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	setTag(t, server, org.key, tg.modelID, "project", "acme")
	setTagLimits(t, server, org.key, "project", "acme", map[string]int64{"download_limit": 0})

	res := startSized(t, tg, org.key, 2000)

	wantStatus(t, res, http.StatusCreated)
}

func TestSettingATagWithLimitsSetsThemAndSettingItWithoutKeepsThem(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a := newModel(t, server, org.key, "a")

	wantStatus(t, call(t, http.MethodPut, tagURL(server, a, "project"), org.key, map[string]any{"value": "acme", "storage_limit": 3000, "download_limit": 500}), http.StatusNoContent)
	limited := tagStorage(t, server, org.key, "project", "acme")
	setTag(t, server, org.key, a, "project", "acme")
	kept := tagStorage(t, server, org.key, "project", "acme")

	want := model.TagStorage{Key: "project", Value: "acme", StorageLimit: 3000, RemainingStorage: 3000, DownloadLimit: 500, Models: []model.ModelUsage{{ID: a, Name: "a"}}, Downloads: noDownloads()}
	if !reflect.DeepEqual(limited, want) || !reflect.DeepEqual(kept, want) {
		t.Fatalf("tag storage = %+v then %+v, want %+v both times", limited, kept, want)
	}
}

func TestATagSetWithAnInvalidLimitIsNotSet(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a := newModel(t, server, org.key, "a")

	res := call(t, http.MethodPut, tagURL(server, a, "project"), org.key, map[string]any{"value": "acme", "download_limit": -2})

	wantRefusal(t, res, http.StatusBadRequest, "download_limit: invalid limit: must be -1 for unlimited or at least 0 bytes")
	wantStatus(t, call(t, http.MethodGet, tagStorageURL(server, "project", "acme"), org.key, nil), http.StatusNotFound)
}
