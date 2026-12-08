package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
)

func modelURL(server *httptest.Server, modelID string) string {
	return server.URL + "/models/" + modelID
}

func drain(t *testing.T) {
	t.Helper()
	if err := job.Drain(context.Background(), testConfig.Jobs, time.Minute, jobHandlers(testConfig.Storage)); err != nil {
		t.Fatalf("drain = %v", err)
	}
}

func listModels(t *testing.T, server *httptest.Server, key string) []model.Model {
	t.Helper()
	res := call(t, http.MethodGet, server.URL+"/models", key, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[[]model.Model](t, res)
}

func TestDeletedModelLeavesTheListAndItsFilesTheBucket(t *testing.T) {
	tests := []struct {
		name     string
		versions int
	}{
		{"with no version", 0},
		{"with two versions holding a build", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newServer(t)
			org := newTenant(t)
			kept := registerModel(t, server, org.key, "kept")
			deleted := newModel(t, server, org.key, "deleted")
			var stored []target
			for range tt.versions {
				tg := buildTarget(server, org, deleted, createVersion(t, server, org.key, deleted, uniqueName()).ID)
				tg.upload(t, server, org.key, newArchive())
				stored = append(stored, tg)
			}

			wantStatus(t, call(t, http.MethodDelete, modelURL(server, deleted), org.key, nil), http.StatusNoContent)
			drain(t)

			if models := listModels(t, server, org.key); !reflect.DeepEqual(models, []model.Model{kept}) {
				t.Fatalf("models = %+v, want only %+v", models, kept)
			}
			for _, tg := range stored {
				wantStatus(t, call(t, http.MethodGet, versionURL(server, deleted, tg.versionID), org.key, nil), http.StatusNotFound)
				wantEmptyBucket(t, tg.prefix(""))
			}
		})
	}
}

func TestDeletedModelsHalfSentUploadIsRefusedAndRemoved(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	archive := bigArchive(t, 6*mib)
	links := tg.start(t, org.key, archive)
	wantStatus(t, chunk(t, server, links.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)

	wantStatus(t, call(t, http.MethodDelete, modelURL(server, tg.modelID), org.key, nil), http.StatusNoContent)
	next := chunk(t, server, links.URL, 5*mib, len(archive), archive[5*mib:])
	drain(t)

	wantStatus(t, next, http.StatusNotFound)
	wantEmptyBucket(t, tg.prefix(links.ID))
}

func TestDeletingAMissingDeletedOrForeignModelAnswersLikeAMissingOne(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t), newTenant(t)
	foreign := registerModel(t, server, owner.key, "detector")
	deleted := newModel(t, server, other.key, "deleted")
	wantStatus(t, call(t, http.MethodDelete, modelURL(server, deleted), other.key, nil), http.StatusNoContent)
	missing := call(t, http.MethodDelete, modelURL(server, uuid.NewV7().String()), other.key, nil)
	tests := []struct {
		name    string
		modelID string
	}{
		{"already deleted", deleted},
		{"another organisation's", foreign.ID},
		{"malformed", "not-a-uuid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := call(t, http.MethodDelete, modelURL(server, tt.modelID), other.key, nil)

			if got.status != http.StatusNotFound || got.status != missing.status || !bytes.Equal(got.body, missing.body) {
				t.Fatalf("answer = %d %s, want 404 like the missing one's %d %s", got.status, got.body, missing.status, missing.body)
			}
		})
	}
	if models := listModels(t, server, owner.key); !reflect.DeepEqual(models, []model.Model{foreign}) {
		t.Fatalf("owner's models = %+v, want %+v kept", models, foreign)
	}
}

type failDeleteOnce struct {
	model.Storage
	prefix string
	failed int
}

func (s *failDeleteOnce) Delete(ctx context.Context, keys ...string) error {
	if s.failed == 0 && strings.HasPrefix(keys[0], s.prefix) {
		s.failed++
		return errors.New("storage unavailable")
	}
	return s.Storage.Delete(ctx, keys...)
}

type retryAtOnce struct {
	job.Queue
	retried int
}

func (q *retryAtOnce) Retry(ctx context.Context, id string, _ time.Duration, reason string) error {
	q.retried++
	return q.Queue.Retry(ctx, id, 0, reason)
}

func TestFailedFileRemovalIsRetriedUntilTheBucketIsEmpty(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	tg.upload(t, server, org.key, newArchive())
	storage := &failDeleteOnce{Storage: testConfig.Storage, prefix: "orgs/" + org.id + "/"}
	queue := &retryAtOnce{Queue: testConfig.Jobs}
	wantStatus(t, call(t, http.MethodDelete, modelURL(server, tg.modelID), org.key, nil), http.StatusNoContent)

	if err := job.Drain(context.Background(), queue, time.Minute, jobHandlers(storage)); err != nil {
		t.Fatalf("drain = %v", err)
	}

	if storage.failed != 1 || queue.retried != 1 {
		t.Fatalf("failed removals = %d, retries = %d, want 1 and 1", storage.failed, queue.retried)
	}
	wantEmptyBucket(t, tg.prefix(""))
}

func TestFileCompletedAsItsModelIsDeletedIsNotFoundAndRemoved(t *testing.T) {
	storage := &cancelDuring{Storage: testConfig.Storage, step: "after its file is completed"}
	cfg := testConfig
	cfg.Storage = storage
	server := newServerWith(t, cfg)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	archive := newArchive()
	links := tg.start(t, org.key, archive)
	storage.cancel = func(ctx context.Context) error { return model.DeleteModel(ctx, cfg.Models, org.id, tg.modelID) }

	res := put(t, server, links.URL, archive)
	drain(t)

	if missing := `{"error":"not found"}` + "\n"; res.status != http.StatusNotFound || string(res.body) != missing {
		t.Fatalf("answer = %d %s, want 404 %s like a missing model", res.status, res.body, missing)
	}
	wantEmptyBucket(t, tg.prefix(links.ID))
}

func TestVersionsAndUploadsStartingDuringADeletionLeaveNothingBehind(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	tg.upload(t, server, org.key, newArchive())
	requests := []*http.Request{request(t, http.MethodDelete, modelURL(server, tg.modelID), org.key, nil)}
	for range 5 {
		requests = append(requests,
			request(t, http.MethodPost, tg.collection, org.key, tg.request(newArchive())),
			request(t, http.MethodPost, versionsURL(server, tg.modelID), org.key, map[string]string{"name": uniqueName()}))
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
	drain(t)

	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	if statuses[0] != http.StatusNoContent {
		t.Fatalf("delete status = %d, want %d", statuses[0], http.StatusNoContent)
	}
	for _, status := range statuses[1:] {
		if status != http.StatusCreated && status != http.StatusNotFound {
			t.Fatalf("creation statuses = %v, want only 201 or 404", statuses[1:])
		}
	}
	wantEmptyBucket(t, "orgs/"+org.id+"/")
}

func TestDeletingABuildItsVersionOrItsModelRemovesItsFiles(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	type outcome struct{ next, unfinished, version int }
	tests := []struct {
		name    string
		deleted func(tg target, versionID, buildID string) string
		want    outcome
	}{
		{"build", func(tg target, _, buildID string) string { return tg.resource(buildID) }, outcome{http.StatusNoContent, 1, http.StatusOK}},
		{"version", func(tg target, versionID, _ string) string {
			return modelURL(server, tg.modelID) + "/versions/" + versionID
		}, outcome{http.StatusNotFound, 0, http.StatusNotFound}},
		{"model", func(tg target, _, _ string) string { return modelURL(server, tg.modelID) }, outcome{http.StatusNotFound, 0, http.StatusNotFound}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tg := newTarget(t, server, org)
			stored := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))
			half := bigArchive(t, 11*mib)
			links := tg.start(t, org.key, half)
			wantStatus(t, chunk(t, server, links.URL, 0, len(half), half[:5*mib]), http.StatusNoContent)
			deleted := tt.deleted(tg, tg.versionID, stored.ID)

			wantStatus(t, call(t, http.MethodDelete, deleted, org.key, nil), http.StatusNoContent)
			fetched := call(t, http.MethodGet, tg.fileURL(stored.ID), org.key, nil)
			again := call(t, http.MethodDelete, deleted, org.key, nil)
			next := chunk(t, server, links.URL, 5*mib, len(half), half[5*mib:10*mib])
			drain(t)

			wantStatus(t, fetched, http.StatusNotFound)
			wantStatus(t, again, http.StatusNotFound)
			prefix := tg.prefix(stored.ID)
			if objects := objectsUnder(t, prefix); len(objects) != 0 {
				t.Fatalf("build objects left = %v, want none", objects)
			}
			got := outcome{next.status, len(unfinishedUploadsUnder(t, prefix)), call(t, http.MethodGet, versionURL(server, tg.modelID, tg.versionID), org.key, nil).status}
			if got != tt.want {
				t.Fatalf("next chunk, unfinished build uploads, version = %+v, want %+v", got, tt.want)
			}
		})
	}
}
