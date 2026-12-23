package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
)

func wantStorage(t *testing.T, server *httptest.Server, key string, want model.OrganizationStorage) {
	t.Helper()
	want.Location, want.Region = model.DefaultLocation, testRegion
	res := call(t, http.MethodGet, server.URL+"/v1/storage", key, nil)
	wantStatus(t, res, http.StatusOK)
	if got := decode[model.OrganizationStorage](t, res); !reflect.DeepEqual(got, want) {
		t.Fatalf("storage = %+v, want %+v", got, want)
	}
}

func sizedBody(tg target, size int64) map[string]any {
	body := tg.request(newArchive())
	body["size"] = size
	return body
}

func startSized(t *testing.T, tg target, key string, size int64) response {
	t.Helper()
	return call(t, http.MethodPost, tg.collection, key, sizedBody(tg, size))
}

func wantStorageRefusal(t *testing.T, res response, limit, left int64) {
	t.Helper()
	wantRefusal(t, res, http.StatusRequestEntityTooLarge, fmt.Sprintf("not enough storage: storage limit of %d bytes, %d left", limit, left))
}

func TestBuildUnderTheStorageLimitIsStoredAndCounted(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	patchOrganization(t, org, organization.Patch{StorageLimit: new(int64(mib))})
	archive := newArchive()

	newTarget(t, server, org).upload(t, server, org.key, archive)

	wantStorage(t, server, org.key, model.OrganizationStorage{UsedStorage: sizeOf(archive), StorageLimit: mib, RemainingStorage: mib - sizeOf(archive)})
}

func TestDeclaredSizeOverTheRemainingStorageIsRefusedNamingTheLimit(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	patchOrganization(t, org, organization.Patch{StorageLimit: new(int64(1000))})
	tg := newTarget(t, server, org)

	res := startSized(t, tg, org.key, 1001)

	wantStorageRefusal(t, res, 1000, 1000)
	wantStorage(t, server, org.key, model.OrganizationStorage{UsedStorage: 0, StorageLimit: 1000, RemainingStorage: 1000})
	wantEmptyBucket(t, tg.prefix)
}

func TestLimitLoweredBelowUsedStorageDeletesNothingAndRefusesTheNextUpload(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	stored := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))
	patchOrganization(t, org, organization.Patch{StorageLimit: new(int64(1))})

	res := startSized(t, tg, org.key, 1)

	wantStorageRefusal(t, res, 1, 0)
	version := decode[model.VersionDetail](t, call(t, http.MethodGet, versionURL(server, tg.modelID, tg.versionID), org.key, nil))
	if len(version.Builds) != 1 || version.Builds[0].ID != stored.ID {
		t.Fatalf("builds = %+v, want the stored %s kept", version.Builds, stored.ID)
	}
}

func TestDeletingAVersionBringsTheOrganizationBackUnderItsLimit(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	archive := newArchive()
	patchOrganization(t, org, organization.Patch{StorageLimit: new(sizeOf(archive))})
	full := newTarget(t, server, org)
	full.upload(t, server, org.key, archive)
	next := buildTarget(server, org, full.modelID, createVersion(t, server, org.key, full.modelID, "v2").ID)
	wantStorageRefusal(t, startSized(t, next, org.key, sizeOf(archive)), sizeOf(archive), 0)

	wantStatus(t, call(t, http.MethodDelete, versionURL(server, full.modelID, full.versionID), org.key, nil), http.StatusNoContent)

	wantStatus(t, startSized(t, next, org.key, sizeOf(archive)), http.StatusCreated)
}

func TestUnlimitedStorageRefusesNothing(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	patchOrganization(t, org, organization.Patch{StorageLimit: new(int64(0))})
	patchOrganization(t, org, organization.Patch{StorageLimit: new(int64(-1))})
	archive := newArchive()

	newTarget(t, server, org).upload(t, server, org.key, archive)

	wantStorage(t, server, org.key, model.OrganizationStorage{UsedStorage: sizeOf(archive), StorageLimit: -1, RemainingStorage: -1})
}

func TestCanceledOrSweptUploadFreesItsReservation(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name string
		free func(t *testing.T, tg target, key string, upload pendingUpload)
	}{
		{"canceled", func(t *testing.T, tg target, key string, upload pendingUpload) {
			wantStatus(t, call(t, http.MethodDelete, tg.uploadURL(upload.ID), key, nil), http.StatusNoContent)
		}},
		{"swept", func(t *testing.T, _ target, _ string, _ pendingUpload) {
			if err := testConfig.Models.CancelExpired(context.Background(), time.Now().Add(2*time.Hour)); err != nil {
				t.Fatalf("CancelExpired = %v", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			patchOrganization(t, org, organization.Patch{StorageLimit: new(int64(1000))})
			tg := newTarget(t, server, org)
			body := sizedBody(tg, 1000)
			body["upload_lifetime"] = 3600
			res := call(t, http.MethodPost, tg.collection, org.key, body)
			wantStatus(t, res, http.StatusCreated)
			wantStorageRefusal(t, startSized(t, tg, org.key, 1000), 1000, 0)

			tt.free(t, tg, org.key, decode[pendingUpload](t, res))

			wantStatus(t, startSized(t, tg, org.key, 1000), http.StatusCreated)
		})
	}
}

func TestConcurrentStartsForTheLastFreeSpaceLetExactlyOneThrough(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name  string
		limit func(t *testing.T, org tenant, tg target)
	}{
		{"organization limit", func(t *testing.T, org tenant, _ target) {
			patchOrganization(t, org, organization.Patch{StorageLimit: new(int64(1000))})
		}},
		{"tag limit", func(t *testing.T, org tenant, tg target) {
			setTag(t, server, org.key, tg.modelID, "project", "acme")
			setTagLimit(t, server, org.key, "project", "acme", 1000)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			tg := newTarget(t, server, org)
			tt.limit(t, org, tg)
			wantOneStartThrough(t, server, org, tg)
		})
	}
}

func wantOneStartThrough(t *testing.T, server *httptest.Server, org tenant, tg target) {
	t.Helper()
	const starts = 5
	requests := make([]*http.Request, starts)
	for i := range requests {
		own := buildTarget(server, org, tg.modelID, createVersion(t, server, org.key, tg.modelID, fmt.Sprintf("v%d", i+2)).ID)
		requests[i] = request(t, http.MethodPost, own.collection, org.key, sizedBody(own, 1000))
	}
	statuses := make([]int, starts)
	errs := make([]error, starts)

	var wg sync.WaitGroup
	for i, req := range requests {
		wg.Go(func() {
			res, err := http.DefaultClient.Do(req)
			if err == nil {
				statuses[i] = res.StatusCode
				err = res.Body.Close()
			}
			errs[i] = err
		})
	}
	wg.Wait()

	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}

	counts := map[int]int{}
	for _, status := range statuses {
		counts[status]++
	}
	if want := map[int]int{http.StatusCreated: 1, http.StatusRequestEntityTooLarge: starts - 1}; !reflect.DeepEqual(counts, want) {
		t.Fatalf("statuses = %v, want %v", counts, want)
	}
}
