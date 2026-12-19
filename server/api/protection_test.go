package api

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"github.com/neblens/kourou/core/domain/model"
)

func protect(t *testing.T, server *httptest.Server, key string, v model.Version, modelID string, protected bool) model.Version {
	t.Helper()
	res := call(t, http.MethodPatch, versionURL(server, modelID, v.ID), key, map[string]bool{"protected": protected})
	wantStatus(t, res, http.StatusOK)
	v.Protected = protected
	if got := decode[model.Version](t, res); !reflect.DeepEqual(got, v) {
		t.Fatalf("patched version = %+v, want %+v", got, v)
	}
	return v
}

func TestDeletingAProtectedVersionItsBuildOrItsModelIsRefusedNotifyingNobodyAndTheBuildStillDownloads(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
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
			modelID := newModel(t, server, org.key, uniqueName())
			v := createVersion(t, server, org.key, modelID, "v1")
			tg := buildTarget(server, org, modelID, v.ID)
			archive := newArchive()
			stored := decode[model.Build](t, tg.upload(t, server, org.key, archive))
			v.UsedStorage = stored.Size
			v = protect(t, server, org.key, v, modelID, true)
			rc := newReceiver(t)
			subscribeUntilDone(t, server, org.key, rc.server.URL)

			res := call(t, http.MethodDelete, tt.deleted(tg, stored.ID), org.key, nil)
			drain(t)

			wantRefusal(t, res, http.StatusConflict, model.ErrVersionProtected.Error())
			wantNoDelivery(t, rc)
			read := call(t, http.MethodGet, versionURL(server, modelID, v.ID), org.key, nil)
			if got, want := decode[model.VersionDetail](t, read), (model.VersionDetail{Version: v, Builds: []model.Build{stored}}); !reflect.DeepEqual(got, want) {
				t.Fatalf("version = %+v, want %+v", got, want)
			}
			downloadLink(t, tg, org.key, stored.ID)
			if got := storedFile(t, org, tg, stored.ID); !bytes.Equal(got, archive) {
				t.Fatalf("build = %q, want %q", got, archive)
			}
		})
	}
}

func TestProtectingTwiceKeepsAVersionProtectedUntilOneUnprotect(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	v := createVersion(t, server, org.key, modelID, "v1")
	protect(t, server, org.key, v, modelID, true)
	protect(t, server, org.key, v, modelID, true)

	refused := call(t, http.MethodDelete, versionURL(server, modelID, v.ID), org.key, nil)
	protect(t, server, org.key, v, modelID, false)
	deleted := call(t, http.MethodDelete, versionURL(server, modelID, v.ID), org.key, nil)

	wantRefusal(t, refused, http.StatusConflict, model.ErrVersionProtected.Error())
	wantStatus(t, deleted, http.StatusNoContent)
	wantStatus(t, call(t, http.MethodGet, versionURL(server, modelID, v.ID), org.key, nil), http.StatusNotFound)
}

func TestProtectingWithoutSayingWhetherIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	v := createVersion(t, server, org.key, modelID, "v1")

	res := call(t, http.MethodPatch, versionURL(server, modelID, v.ID), org.key, map[string]any{})

	wantRefusal(t, res, http.StatusBadRequest, "invalid request: protected must be true or false")
}

func TestAProtectionRacingADeletionNeverLeavesAProtectedVersionDeleted(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tests := []struct {
		name    string
		deleted func(modelID, versionID string) string
	}{
		{"version", func(modelID, versionID string) string { return versionURL(server, modelID, versionID) }},
		{"model", func(modelID, _ string) string { return modelURL(server, modelID) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for range 5 {
				modelID := newModel(t, server, org.key, uniqueName())
				v := createVersion(t, server, org.key, modelID, "v1")
				requests := []*http.Request{
					request(t, http.MethodPatch, versionURL(server, modelID, v.ID), org.key, map[string]bool{"protected": true}),
					request(t, http.MethodDelete, tt.deleted(modelID, v.ID), org.key, nil),
				}
				statuses := make([]int, len(requests))
				errs := make([]error, len(requests))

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
				read := call(t, http.MethodGet, versionURL(server, modelID, v.ID), org.key, nil).status
				protectedFirst := [3]int{http.StatusOK, http.StatusConflict, http.StatusOK}
				deletedFirst := [3]int{http.StatusNotFound, http.StatusNoContent, http.StatusNotFound}
				if got := [3]int{statuses[0], statuses[1], read}; got != protectedFirst && got != deletedFirst {
					t.Fatalf("protect, delete, then read = %v, want %v or %v", got, protectedFirst, deletedFirst)
				}
			}
		})
	}
}
