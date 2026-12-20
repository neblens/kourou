package api

import (
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
)

func addTagStorage(t *testing.T, org tenant, tag model.Tag, month time.Time, n int64) {
	t.Helper()
	seedRows(t, "INSERT INTO api.tag_storage_usage VALUES ($1, $2, $3, $4, $5)", org.id, tag.Key, tag.Value, month, n)
}

func lastMonth() time.Time {
	return organization.MonthOf(time.Now()).AddDate(0, -1, 0)
}

func wantMonths(t *testing.T, got, want []model.MonthUsage) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("months = %+v, want %+v", got, want)
	}
}

func TestDeletingABuildItsVersionOrItsModelLowersEachOfItsTagsThisMonth(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name    string
		deleted func(tg target, buildID string) string
	}{
		{"build", func(tg target, buildID string) string { return tg.resource(buildID) }},
		{"version", func(tg target, _ string) string { return versionURL(server, tg.modelID, tg.versionID) }},
		{"model", func(tg target, _ string) string { return modelURL(server, tg.modelID) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			kept, tg := newTarget(t, server, org), newTarget(t, server, org)
			for _, modelID := range []string{kept.modelID, tg.modelID} {
				setTag(t, server, org.key, modelID, "org", "a")
				setTag(t, server, org.key, modelID, "site", "lyon")
			}
			keptArchive := newArchive()
			kept.upload(t, server, org.key, keptArchive)
			stored := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))

			wantStatus(t, call(t, http.MethodDelete, tt.deleted(tg, stored.ID), org.key, nil), http.StatusNoContent)

			wantMonths(t, tagStorage(t, server, org.key, "org", "a").Months, thisMonth(sizeOf(keptArchive)))
			wantMonths(t, tagStorage(t, server, org.key, "site", "lyon").Months, thisMonth(sizeOf(keptArchive)))
		})
	}
}

func TestAMonthCarriesTheLatestEarlierLevelAndAMonthBeforeAnyRecordReadsZero(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a := newModel(t, server, org.key, "a")
	setTag(t, server, org.key, a, "project", "acme")
	acme := model.Tag{Key: "project", Value: "acme"}
	addTagStorage(t, org, acme, time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC), 5)
	addTagStorage(t, org, acme, time.Date(2020, time.March, 1, 0, 0, 0, 0, time.UTC), 7)
	query := "?from=2019-12&to=2020-04"

	byTag := call(t, http.MethodGet, tagStorageURL(server, "project", "acme")+query, org.key, nil)
	byKey := call(t, http.MethodGet, keyStorageURL(server, "project")+query, org.key, nil)

	months := []model.MonthUsage{{Month: "2019-12"}, {Month: "2020-01", StoredBytes: 5}, {Month: "2020-02", StoredBytes: 5}, {Month: "2020-03", StoredBytes: 7}, {Month: "2020-04", StoredBytes: 7}}
	wantStatus(t, byTag, http.StatusOK)
	wantStatus(t, byKey, http.StatusOK)
	wantMonths(t, decode[model.TagStorage](t, byTag).Months, months)
	wantKeyStorage(t, decode[model.KeyStorage](t, byKey), model.KeyStorage{Key: "project", Values: []model.TagUsage{{Value: "acme", StorageLimit: organization.Unlimited, DownloadLimit: organization.Unlimited, Months: months}}})
}

func TestRemovingOrReplacingATagMovesTheModelsBytesOutOfTheOldValueThisMonthOnly(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name   string
		change func(t *testing.T, org tenant, modelID string)
	}{
		{"removed", func(t *testing.T, org tenant, modelID string) {
			wantStatus(t, call(t, http.MethodDelete, tagURL(server, modelID, "project"), org.key, nil), http.StatusNoContent)
		}},
		{"replaced", func(t *testing.T, org tenant, modelID string) { setTag(t, server, org.key, modelID, "project", "beta") }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			a := newModel(t, server, org.key, "a")
			setTag(t, server, org.key, a, "project", "acme")
			storeBuild(t, server, org, a, newArchive())
			addTagStorage(t, org, model.Tag{Key: "project", Value: "acme"}, lastMonth(), 9)

			tt.change(t, org, a)

			last := lastMonth().Format(organization.MonthLayout)
			res := call(t, http.MethodGet, tagStorageURL(server, "project", "acme")+"?from="+last, org.key, nil)
			wantStatus(t, res, http.StatusOK)
			wantMonths(t, decode[model.TagStorage](t, res).Months, []model.MonthUsage{{Month: last, StoredBytes: 9}, {Month: currentMonth()}})
		})
	}
}

func TestATagNoModelCarriesIsShownWhileAMonthOfTheRangeHasStoredOrDownloadedBytes(t *testing.T) {
	server := newServer(t)
	gone := model.Tag{Key: "project", Value: "gone"}
	january := time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		seed   func(t *testing.T, org tenant)
		months []model.MonthUsage
	}{
		{"downloaded", func(t *testing.T, org tenant) { addTagDownloads(t, org, gone, january, 5) }, []model.MonthUsage{{Month: "2020-01", DownloadedBytes: 5}, {Month: "2020-02"}}},
		{"stored", func(t *testing.T, org tenant) { addTagStorage(t, org, gone, january, 5) }, []model.MonthUsage{{Month: "2020-01", StoredBytes: 5}, {Month: "2020-02", StoredBytes: 5}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			tt.seed(t, org)

			byTag := call(t, http.MethodGet, tagStorageURL(server, "project", "gone")+"?from=2020-01&to=2020-02", org.key, nil)
			byKey := call(t, http.MethodGet, keyStorageURL(server, "project")+"?from=2020-01&to=2020-02", org.key, nil)
			before := call(t, http.MethodGet, tagStorageURL(server, "project", "gone")+"?from=2019-12&to=2019-12", org.key, nil)

			wantStatus(t, byTag, http.StatusOK)
			wantStatus(t, byKey, http.StatusOK)
			wantTag := model.TagStorage{Key: "project", Value: "gone", StorageLimit: organization.Unlimited, RemainingStorage: organization.Unlimited, DownloadLimit: organization.Unlimited, Models: []model.ModelUsage{}, Months: tt.months}
			if got := decode[model.TagStorage](t, byTag); !reflect.DeepEqual(got, wantTag) {
				t.Fatalf("tag storage = %+v, want %+v", got, wantTag)
			}
			wantKeyStorage(t, decode[model.KeyStorage](t, byKey), model.KeyStorage{Key: "project", Values: []model.TagUsage{{Value: "gone", StorageLimit: organization.Unlimited, DownloadLimit: organization.Unlimited, Months: tt.months}}})
			wantStatus(t, before, http.StatusNotFound)
		})
	}
}
