package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/subscription"
)

func getModel(t *testing.T, server *httptest.Server, key, modelID string) model.ModelDetail {
	t.Helper()
	res := call(t, http.MethodGet, modelURL(server, modelID), key, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[model.ModelDetail](t, res)
}

func named(id, name string) subscription.Named {
	return subscription.Named{ID: id, Name: name}
}

func storedEventBuild(b model.Build) subscription.StoredBuild {
	return subscription.StoredBuild{Build: usageOf(b), SHA256: b.SHA256}
}

func wantEvent(t *testing.T, got, want subscription.Event) {
	t.Helper()
	want.ID, want.CreatedAt, want.Storage.ComputedAt = got.ID, got.CreatedAt, got.Storage.ComputedAt
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("event = %+v, want %+v", got, want)
	}
}

func TestDeletedBuildIsPostedSignedNamingItWithTheModelTotalLoweredByItsSize(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	m := registerModel(t, server, org.key, uniqueName())
	v := createVersion(t, server, org.key, m.ID, "v1")
	tg := buildTarget(server, org, m.ID, v.ID)
	kept := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))
	deleted := decode[model.Build](t, tg.upload(t, server, org.key, bigArchive(t, 1000)))
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)

	wantStatus(t, call(t, http.MethodDelete, tg.resource(deleted.ID), org.key, nil), http.StatusNoContent)
	drain(t)

	wantEvent(t, onlyEvent(t, rc, s.Secret), subscription.Event{
		Type:    "build.deleted",
		Model:   named(m.ID, m.Name),
		Version: named(v.ID, v.Name),
		Build:   storedEventBuild(deleted),
		Storage: subscription.Storage{
			ModelUsedStorage: kept.Size,
			Versions:         []subscription.VersionUsage{{ID: v.ID, Name: v.Name, UsedStorage: kept.Size, Builds: []subscription.Build{usageOf(kept)}}},
			Tags:             []model.TagTotal{},
		},
	})
}

func TestDeletedVersionOfThreeBuildsIsPostedOnceAndNoLongerListed(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	m := registerModel(t, server, org.key, uniqueName())
	v1 := createVersion(t, server, org.key, m.ID, "v1")
	kept := decode[model.Build](t, buildTarget(server, org, m.ID, v1.ID).upload(t, server, org.key, newArchive()))
	v2 := createVersion(t, server, org.key, m.ID, "v2")
	deleted := buildTarget(server, org, m.ID, v2.ID)
	for range 3 {
		deleted.upload(t, server, org.key, newArchive())
	}
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)

	wantStatus(t, call(t, http.MethodDelete, versionURL(server, m.ID, v2.ID), org.key, nil), http.StatusNoContent)
	drain(t)

	wantEvent(t, onlyEvent(t, rc, s.Secret), subscription.Event{
		Type:    "version.deleted",
		Model:   named(m.ID, m.Name),
		Version: named(v2.ID, v2.Name),
		Storage: subscription.Storage{
			ModelUsedStorage: kept.Size,
			Versions:         []subscription.VersionUsage{{ID: v1.ID, Name: v1.Name, UsedStorage: kept.Size, Builds: []subscription.Build{usageOf(kept)}}},
			Tags:             []model.TagTotal{},
		},
	})
}

func TestDeletedModelIsPostedWithNoVersionLeftAndItsTagsTotalsAfterTheDelete(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	m := registerModel(t, server, org.key, uniqueName())
	buildTarget(server, org, m.ID, createVersion(t, server, org.key, m.ID, "v1").ID).upload(t, server, org.key, newArchive())
	setTag(t, server, org.key, m.ID, "project", "acme")
	setTagLimit(t, server, org.key, "project", "acme", 1<<30)
	sibling := newTarget(t, server, org)
	setTag(t, server, org.key, sibling.modelID, "project", "acme")
	sibling.upload(t, server, org.key, newArchive())
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)

	wantStatus(t, call(t, http.MethodDelete, modelURL(server, m.ID), org.key, nil), http.StatusNoContent)
	drain(t)

	project := tagStorage(t, server, org.key, "project", "acme")
	wantEvent(t, onlyEvent(t, rc, s.Secret), subscription.Event{
		Type:  "model.deleted",
		Model: named(m.ID, m.Name),
		Storage: subscription.Storage{
			Versions: []subscription.VersionUsage{},
			Tags:     []model.TagTotal{{Key: "project", Value: "acme", UsedStorage: project.UsedStorage, StorageLimit: project.StorageLimit}},
		},
	})
}

func TestCanceledOrExpiredUploadIsPostedWithItsReasonAndNoLongerCounted(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name   string
		free   func(t *testing.T, tg target, key, buildID string)
		reason string
	}{
		{"canceled", func(t *testing.T, tg target, key, buildID string) {
			wantStatus(t, call(t, http.MethodDelete, tg.uploadURL(buildID), key, nil), http.StatusNoContent)
		}, "canceled"},
		{"swept once expired", func(t *testing.T, _ target, _, _ string) {
			if err := testConfig.Models.CancelExpired(context.Background(), time.Now().Add(2*time.Hour)); err != nil {
				t.Fatalf("CancelExpired = %v", err)
			}
		}, "expired"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			m := registerModel(t, server, org.key, uniqueName())
			v := createVersion(t, server, org.key, m.ID, "v1")
			tg := buildTarget(server, org, m.ID, v.ID)
			kept := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))
			content := bigArchive(t, 1000)
			body := buildPair("litert", "int8", content)
			body["upload_lifetime"] = 3600
			res := call(t, http.MethodPost, tg.collection, org.key, body)
			wantStatus(t, res, http.StatusCreated)
			pending := decode[pendingUpload](t, res)
			rc := newReceiver(t)
			s := subscribe(t, server, org.key, rc.server.URL)

			tt.free(t, tg, org.key, pending.ID)
			drain(t)

			wantEvent(t, onlyEvent(t, rc, s.Secret), subscription.Event{
				Type:    "upload.canceled",
				Model:   named(m.ID, m.Name),
				Version: named(v.ID, v.Name),
				Build:   subscription.StoredBuild{Build: subscription.Build{ID: pending.ID, Runtime: "litert", Quantization: "int8", Size: sizeOf(content)}, SHA256: checksum(content)},
				Reason:  tt.reason,
				Storage: subscription.Storage{
					ModelUsedStorage: kept.Size,
					Versions:         []subscription.VersionUsage{{ID: v.ID, Name: v.Name, UsedStorage: kept.Size, Builds: []subscription.Build{usageOf(kept)}}},
					Tags:             []model.TagTotal{},
				},
			})
		})
	}
}

func TestNewUploadReplacingAnExpiredOneBeforeTheSweepPostsTheOldOneAsExpired(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	m := registerModel(t, server, org.key, uniqueName())
	v := createVersion(t, server, org.key, m.ID, "v1")
	tg := buildTarget(server, org, m.ID, v.ID)
	content := bigArchive(t, 1000)
	res := call(t, http.MethodPost, tg.collection, org.key, buildPair("litert", "int8", content))
	wantStatus(t, res, http.StatusCreated)
	expired := decode[pendingUpload](t, res)
	seedRows(t, "UPDATE api.builds SET upload_expires_at = now() - interval '1 minute' WHERE id = $1", expired.ID)
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)

	wantStatus(t, call(t, http.MethodPost, tg.collection, org.key, buildPair("litert", "int8", newArchive())), http.StatusCreated)
	drain(t)

	got := onlyEvent(t, rc, s.Secret)
	wantEvent(t, got, subscription.Event{
		Type:    "upload.canceled",
		Model:   named(m.ID, m.Name),
		Version: named(v.ID, v.Name),
		Build:   subscription.StoredBuild{Build: subscription.Build{ID: expired.ID, Runtime: "litert", Quantization: "int8", Size: sizeOf(content)}, SHA256: checksum(content)},
		Reason:  "expired",
		Storage: got.Storage,
	})
}

type changeBeforeRetry struct {
	job.Queue
	change func()
}

func (q *changeBeforeRetry) Retry(ctx context.Context, id string, _ time.Duration, reason string) error {
	if q.change != nil {
		q.change()
		q.change = nil
	}
	return q.Queue.Retry(ctx, id, 0, reason)
}

func TestRetriedNotificationCarriesTheStorageComputedAtTheRetry(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	m := registerModel(t, server, org.key, uniqueName())
	v := createVersion(t, server, org.key, m.ID, "v1")
	tg := buildTarget(server, org, m.ID, v.ID)
	kept := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))
	first := decode[model.Build](t, tg.upload(t, server, org.key, bigArchive(t, 1000)))
	second := decode[model.Build](t, tg.upload(t, server, org.key, bigArchive(t, 2000)))
	rc := newReceiver(t, http.StatusServiceUnavailable)
	s := subscribe(t, server, org.key, rc.server.URL)
	wantStatus(t, call(t, http.MethodDelete, tg.resource(first.ID), org.key, nil), http.StatusNoContent)
	var changedAt time.Time
	queue := &changeBeforeRetry{Queue: testConfig.Jobs, change: func() {
		wantStatus(t, call(t, http.MethodDelete, tg.resource(second.ID), org.key, nil), http.StatusNoContent)
		changedAt = time.Now()
	}}

	drainWith(t, queue, jobHandlers(testConfig, testWebhooks, time.Now))

	var retried []subscription.Event
	for _, d := range rc.deliveries() {
		if e := signed(t, d, s.Secret); e.Build.ID == first.ID {
			retried = append(retried, e)
		}
	}
	if len(retried) != 2 {
		t.Fatalf("deliveries of the first deletion = %d, want a failed one and its retry", len(retried))
	}
	got := retried[1]
	if !got.Storage.ComputedAt.After(changedAt) {
		t.Fatalf("retry computed at %v, want after the second deletion at %v", got.Storage.ComputedAt, changedAt)
	}
	wantEvent(t, got, subscription.Event{
		Type:    "build.deleted",
		Model:   named(m.ID, m.Name),
		Version: named(v.ID, v.Name),
		Build:   storedEventBuild(first),
		Storage: subscription.Storage{
			ModelUsedStorage: kept.Size,
			Versions:         []subscription.VersionUsage{{ID: v.ID, Name: v.Name, UsedStorage: kept.Size, Builds: []subscription.Build{usageOf(kept)}}},
			Tags:             []model.TagTotal{},
		},
	})
}

func TestModelAndVersionReadsGiveTheStorageOfTheLastNotification(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	m := registerModel(t, server, org.key, uniqueName())
	setTag(t, server, org.key, m.ID, "project", "acme")
	setTag(t, server, org.key, m.ID, "site", "lyon")
	setTagLimit(t, server, org.key, "project", "acme", 1<<30)
	buildTarget(server, org, m.ID, createVersion(t, server, org.key, m.ID, "v1").ID).upload(t, server, org.key, newArchive())
	tagged := newTarget(t, server, org)
	setTag(t, server, org.key, tagged.modelID, "project", "acme")
	tagged.upload(t, server, org.key, newArchive())
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)
	buildTarget(server, org, m.ID, createVersion(t, server, org.key, m.ID, "v2").ID).upload(t, server, org.key, bigArchive(t, 1000))
	drain(t)
	storage := onlyEvent(t, rc, s.Secret).Storage

	gotModel, gotVersions := getModel(t, server, org.key, m.ID), listVersions(t, server, org.key, m.ID)

	m.Tags, m.UsedStorage = map[string]string{"project": "acme", "site": "lyon"}, storage.ModelUsedStorage
	if want := (model.ModelDetail{Model: m, TagStorage: storage.Tags}); !reflect.DeepEqual(gotModel, want) {
		t.Fatalf("model = %+v, want %+v", gotModel, want)
	}
	gotUsed, wantUsed := map[string]int64{}, map[string]int64{}
	for _, v := range gotVersions {
		gotUsed[v.ID] = v.UsedStorage
	}
	for _, v := range storage.Versions {
		wantUsed[v.ID] = v.UsedStorage
	}
	if !reflect.DeepEqual(gotUsed, wantUsed) {
		t.Fatalf("versions used storage = %v, want %v", gotUsed, wantUsed)
	}
}
