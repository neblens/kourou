package api

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/location"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/server/common/driver/storage"
	"github.com/neblens/kourou/server/common/driver/storage/s3"
	"github.com/neblens/kourou/server/common/driver/storage/s3/s3test"
)

func declareLocation(t *testing.T, keys model.Keys, place s3.Config) string {
	t.Helper()
	name := "loc-" + strings.ToLower(rand.Text())
	pairs := location.CredentialPairs{API: &location.Credentials{AccessKeyID: place.AccessKeyID, SecretAccessKey: place.SecretAccessKey}, Devices: &location.Credentials{AccessKeyID: "devices", SecretAccessKey: "devices"}}
	d := location.Declaration{Name: name, Bucket: place.Bucket, Region: "eu-west-3", Endpoint: place.Endpoint, CredentialPairs: pairs}
	if _, err := location.Create(context.Background(), testOwner.Locations(), keys, testOwner.Install(), d); err != nil {
		t.Fatal(err)
	}
	return name
}

func attach(t *testing.T, org tenant, name string) {
	t.Helper()
	patchOrganization(t, org, organization.Patch{StorageLocation: &name})
}

func attachDespiteBuilds(t *testing.T, org tenant, name string) {
	t.Helper()
	seedRows(t, "UPDATE admin.organizations SET storage_location = $2 WHERE id = $1::uuid", org.id, name)
}

func refuseKeys(t *testing.T, name string) {
	t.Helper()
	wrong := location.CredentialPairs{API: &location.Credentials{AccessKeyID: testS3.AccessKeyID, SecretAccessKey: "wrong-secret"}}
	if _, err := location.SetCredentials(context.Background(), testOwner.Locations(), nil, testOwner.Install(), name, wrong); err != nil {
		t.Fatal(err)
	}
}

func (tg target) links(t *testing.T, org tenant, buildID string) pendingUpload {
	t.Helper()
	res := call(t, http.MethodGet, tg.uploadURL(buildID), org.key, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[pendingUpload](t, res)
}

func filesIn(t *testing.T, bucket, prefix string) []string {
	t.Helper()
	return append(objectsIn(t, bucket, prefix), unfinishedUploadsIn(t, bucket, prefix)...)
}

func TestAnUploadInANamedLocationIsResumedAndStoredOnlyThereAndCountsInUsedStorage(t *testing.T) {
	tests := []struct {
		name string
		cfg  func(t *testing.T) Config
	}{
		{"plaintext key pair", func(*testing.T) Config { return testConfig }},
		{"encrypted key pair", withMasterKey},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, cfg := context.Background(), tt.cfg(t)
			cfg.Storage = storage.NewResolver(testBucket, testPlaces, cfg.Keys)
			server, org, place := newServerWith(t, cfg), newTenant(t), s3test.NewBucket(t)
			tg := newTarget(t, server, org)
			name := declareLocation(t, cfg.Keys, place)
			attach(t, org, name)
			t.Cleanup(func() {
				if err := model.DeleteModel(ctx, cfg.Models, org.id, tg.modelID); err != nil {
					t.Error(err)
				}
				drainWith(t, cfg.Jobs, jobHandlers(cfg, testWebhooks, time.Now))
				attach(t, org, model.DefaultLocation)
				if err := location.Delete(ctx, testOwner.Locations(), name); err != nil {
					t.Error(err)
				}
			})
			archive := bigArchive(t, 6*mib)
			started := tg.start(t, org.key, archive)
			wantStatus(t, chunk(t, server, started.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)

			res := chunk(t, server, tg.links(t, org, started.ID).URL, 5*mib, len(archive), archive[5*mib:])

			wantStatus(t, res, http.StatusCreated)
			stored := decode[model.Build](t, res)
			version := decode[model.VersionDetail](t, call(t, http.MethodGet, versionURL(server, tg.modelID, tg.versionID), org.key, nil))
			if !reflect.DeepEqual(version.Builds, []model.Build{stored}) || stored.Location != name {
				t.Fatalf("version builds = %+v, want the stored %+v in %s", version.Builds, stored, name)
			}
			if there := objectsIn(t, place.Bucket, tg.prefix); len(there) != 1 {
				t.Fatalf("objects in the location = %q, want the build's one", there)
			}
			wantEmptyBucket(t, tg.prefix)
			got := decode[map[string]any](t, call(t, http.MethodGet, server.URL+"/v1/storage", org.key, nil))
			if want := map[string]any{"used_storage": float64(len(archive)), "storage_limit": float64(-1), "remaining_storage": float64(-1), "location": name, "region": "eu-west-3"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("storage = %v, want %v", got, want)
			}
		})
	}
}

func TestDeletingAModelRemovesEachFileFromItsOwnBucket(t *testing.T) {
	server, org, place := newServer(t), newTenant(t), s3test.NewBucket(t)
	tg := newTarget(t, server, org)
	tg.upload(t, server, org.key, newArchive())
	attachDespiteBuilds(t, org, declareLocation(t, nil, place))
	tg.upload(t, server, org.key, newArchive())
	if here, there := len(filesIn(t, testS3.Bucket, tg.prefix)), len(filesIn(t, place.Bucket, tg.prefix)); here != 1 || there != 1 {
		t.Fatalf("files in the default bucket = %d and in the location = %d, want 1 and 1", here, there)
	}

	wantStatus(t, call(t, http.MethodDelete, modelURL(server, tg.modelID), org.key, nil), http.StatusNoContent)
	drain(t)

	if here, there := len(filesIn(t, testS3.Bucket, tg.prefix)), len(filesIn(t, place.Bucket, tg.prefix)); here != 0 || there != 0 {
		t.Fatalf("files left in the default bucket = %d and in the location = %d, want none", here, there)
	}
}

func TestCancelingAnUploadInANamedLocationRemovesItsPartsThere(t *testing.T) {
	server, org, place := newServer(t), newTenant(t), s3test.NewBucket(t)
	tg := newTarget(t, server, org)
	archive := bigArchive(t, 6*mib)
	attach(t, org, declareLocation(t, nil, place))
	links := tg.start(t, org.key, archive)
	wantStatus(t, chunk(t, server, links.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)
	if there := len(filesIn(t, place.Bucket, tg.prefix)); there != 1 {
		t.Fatalf("unfinished uploads in the location = %d, want 1", there)
	}

	wantStatus(t, call(t, http.MethodDelete, tg.uploadURL(links.ID), org.key, nil), http.StatusNoContent)
	drain(t)

	if left := len(filesIn(t, place.Bucket, tg.prefix)); left != 0 {
		t.Fatalf("files left in the location = %d, want none", left)
	}
}

func TestAnUploadWhoseLocationIsNoLongerDeclaredIsAnInternalErrorNotAMissingBuild(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	tg, archive := newTarget(t, server, org), newArchive()
	started := tg.start(t, org.key, archive)
	seedRows(t, "UPDATE api.builds SET location = 'undeclared' WHERE id = $1::uuid", started.ID)
	t.Cleanup(func() {
		if err := model.DeleteModel(context.Background(), testConfig.Models, org.id, tg.modelID); err != nil {
			t.Error(err)
		}
		drainWith(t, giveUpAtOnce{Queue: testConfig.Jobs}, jobHandlers(testConfig, testWebhooks, time.Now))
	})

	res := put(t, server, started.URL, archive)

	if want := `{"error":"internal error"}` + "\n"; res.status != http.StatusInternalServerError || string(res.body) != want {
		t.Fatalf("answer = %d %s, want 500 %s", res.status, res.body, want)
	}
}

func TestABucketThatIsGoneFreesItsLocationWhileTheRemovalFromOneRefusingItsKeysIsRetried(t *testing.T) {
	ctx := context.Background()
	server, org, place := newServer(t), newTenant(t), s3test.NewBucket(t)
	tg := newTarget(t, server, org)
	gone, refusing := declareLocation(t, nil, place), declareLocation(t, nil, s3test.NewBucket(t))
	attach(t, org, gone)
	tg.upload(t, server, org.key, newArchive())
	attachDespiteBuilds(t, org, refusing)
	tg.upload(t, server, org.key, newArchive())
	refuseKeys(t, refusing)
	if err := s3test.RemoveBucket(ctx, place); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { seedRows(t, "DELETE FROM api.jobs WHERE organization_id = $1::uuid", org.id) })
	wantStatus(t, call(t, http.MethodDelete, modelURL(server, tg.modelID), org.key, nil), http.StatusNoContent)
	attach(t, org, model.DefaultLocation)

	drain(t)

	if err := location.Delete(ctx, testOwner.Locations(), gone); err != nil {
		t.Errorf("deleting the location whose bucket is gone = %v, want none", err)
	}
	if err := location.Delete(ctx, testOwner.Locations(), refusing); !errors.Is(err, location.ErrInUse) {
		t.Errorf("deleting the location refusing its keys = %v, want it still in use", err)
	}
}
