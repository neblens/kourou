package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
)

func addTagDownloads(t *testing.T, org tenant, tag model.Tag, month time.Time, n int64) {
	t.Helper()
	if err := testOwner.Downloads().AddDownloadedBytes(context.Background(), map[model.MonthlyDownload]int64{{OrganizationID: org.id, Key: tag.Key, Value: tag.Value, Month: month}: n}); err != nil {
		t.Fatal(err)
	}
}

func currentMonth() string {
	return organization.MonthOf(time.Now()).Format(organization.MonthLayout)
}

func noDownloads() []model.MonthDownloads {
	return []model.MonthDownloads{{Month: currentMonth()}}
}

func keyStorageURL(server *httptest.Server, key string) string {
	return server.URL + "/v1/tags/" + url.PathEscape(key)
}

func TestATagsDownloadsAreListedMonthByMonthOldestFirstZerosIncluded(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a := newModel(t, server, org.key, "a")
	setTag(t, server, org.key, a, "project", "acme")
	acme := model.Tag{Key: "project", Value: "acme"}
	addTagDownloads(t, org, acme, time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC), 5)
	addTagDownloads(t, org, acme, time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC), 7)
	addTagDownloads(t, org, acme, time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC), 11)
	query := "?from=2026-01&to=2026-03"

	byTag := call(t, http.MethodGet, tagStorageURL(server, "project", "acme")+query, org.key, nil)
	byKey := call(t, http.MethodGet, keyStorageURL(server, "project")+query, org.key, nil)

	downloads := []model.MonthDownloads{{Month: "2026-01", DownloadedBytes: 5}, {Month: "2026-02"}, {Month: "2026-03", DownloadedBytes: 7}}
	wantStatus(t, byTag, http.StatusOK)
	wantStatus(t, byKey, http.StatusOK)
	wantTag := model.TagStorage{Key: "project", Value: "acme", StorageLimit: organization.Unlimited, RemainingStorage: organization.Unlimited, DownloadLimit: organization.Unlimited, Models: []model.ModelUsage{{ID: a, Name: "a"}}, Downloads: downloads}
	wantKey := model.KeyStorage{Key: "project", Values: []model.TagUsage{{Value: "acme", StorageLimit: organization.Unlimited, DownloadLimit: organization.Unlimited, Downloads: downloads}}}
	if got := decode[model.TagStorage](t, byTag); !reflect.DeepEqual(got, wantTag) {
		t.Fatalf("tag storage = %+v, want %+v", got, wantTag)
	}
	wantKeyStorage(t, decode[model.KeyStorage](t, byKey), wantKey)
}

func TestATagNoModelCarriesIsShownWhileItHasDownloadsInTheRange(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	addTagDownloads(t, org, model.Tag{Key: "project", Value: "gone"}, organization.MonthOf(time.Now()), 5)

	byTag := tagStorage(t, server, org.key, "project", "gone")
	byKey := keyStorage(t, server, org.key, "project")
	before := call(t, http.MethodGet, tagStorageURL(server, "project", "gone")+"?to=2026-01", org.key, nil)

	downloads := []model.MonthDownloads{{Month: currentMonth(), DownloadedBytes: 5}}
	wantTag := model.TagStorage{Key: "project", Value: "gone", StorageLimit: organization.Unlimited, RemainingStorage: organization.Unlimited, DownloadLimit: organization.Unlimited, Models: []model.ModelUsage{}, Downloads: downloads}
	if !reflect.DeepEqual(byTag, wantTag) {
		t.Fatalf("tag storage = %+v, want %+v", byTag, wantTag)
	}
	wantKeyStorage(t, byKey, model.KeyStorage{Key: "project", Values: []model.TagUsage{{Value: "gone", StorageLimit: organization.Unlimited, DownloadLimit: organization.Unlimited, Downloads: downloads}}})
	wantStatus(t, before, http.StatusNotFound)
}

func TestAnInvalidMonthRangeIsRefusedOnBothTagRoutes(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	for _, route := range []string{keyStorageURL(server, "project"), tagStorageURL(server, "project", "acme")} {
		res := call(t, http.MethodGet, route+"?from=2026-03&to=2026-02", org.key, nil)

		wantRefusal(t, res, http.StatusBadRequest, "invalid month: must be YYYY-MM, from no later than to, spanning at most 12 months")
	}
}
