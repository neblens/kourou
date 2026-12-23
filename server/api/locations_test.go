package api

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
	"uuid"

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
	d := location.Declaration{Name: name, Bucket: place.Bucket, Endpoint: place.Endpoint, CredentialPairs: pairs}
	if _, err := location.Create(context.Background(), testOwner.Locations(), keys, testOwner.Install(), d); err != nil {
		t.Fatal(err)
	}
	return name
}

func (tg target) startAt(t *testing.T, org tenant, cfg Config, name string, content []byte) pendingUpload {
	t.Helper()
	req := tg.request(content)
	b := model.Build{Runtime: req["runtime"].(string), Quantization: req["quantization"].(string), SHA256: checksum(content), Size: sizeOf(content), Location: name}
	f := model.FileRef{ModelID: tg.modelID, VersionID: tg.versionID}
	started, err := model.StartBuildUpload(context.Background(), cfg.Logs, cfg.Models, cfg.Storage, cfg.Keys, org.id, f, b, testMaxFileSize, organization.Unlimited, model.DefaultUploadLifetime, "")
	if err != nil {
		t.Fatal(err)
	}
	return tg.links(t, org, started.ID)
}

func (tg target) links(t *testing.T, org tenant, buildID string) pendingUpload {
	t.Helper()
	res := call(t, http.MethodGet, tg.uploadURL(buildID), org.key, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[pendingUpload](t, res)
}

func (tg target) storeAt(t *testing.T, server *httptest.Server, org tenant, name string) {
	t.Helper()
	content := newArchive()
	wantStatus(t, put(t, server, tg.startAt(t, org, testConfig, name, content).URL, content), http.StatusCreated)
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
			t.Cleanup(func() {
				if err := model.DeleteModel(ctx, cfg.Models, org.id, tg.modelID); err != nil {
					t.Error(err)
				}
				drainWith(t, cfg.Jobs, jobHandlers(cfg, testWebhooks, time.Now))
				if err := location.Delete(ctx, testOwner.Locations(), name); err != nil {
					t.Error(err)
				}
			})
			archive := bigArchive(t, 6*mib)
			started := tg.startAt(t, org, cfg, name, archive)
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
			used := decode[model.OrganizationStorage](t, call(t, http.MethodGet, server.URL+"/v1/storage", org.key, nil)).UsedStorage
			if used != sizeOf(archive) {
				t.Fatalf("used storage = %d, want %d", used, len(archive))
			}
		})
	}
}

func TestDeletingAModelRemovesEachFileFromItsOwnBucket(t *testing.T) {
	server, org, place := newServer(t), newTenant(t), s3test.NewBucket(t)
	tg := newTarget(t, server, org)
	tg.upload(t, server, org.key, newArchive())
	tg.storeAt(t, server, org, declareLocation(t, nil, place))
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
	links := tg.startAt(t, org, testConfig, declareLocation(t, nil, place), archive)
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
	b := model.Build{ID: uuid.NewV7().String(), Runtime: "onnxruntime", Quantization: "fp32", SHA256: checksum(archive), Size: sizeOf(archive), Location: "undeclared"}
	f := model.FileRef{ModelID: tg.modelID, VersionID: tg.versionID, BuildID: b.ID}
	u := model.Upload{Size: b.Size, Object: uuid.NewV7().String(), StorageUploadID: "storage-upload"}
	if err := testConfig.Models.CreateBuild(context.Background(), org.id, f, b, time.Now().Add(time.Hour), u, organization.Unlimited, model.Idempotency{}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := model.DeleteModel(context.Background(), testConfig.Models, org.id, tg.modelID); err != nil {
			t.Error(err)
		}
		drainWith(t, giveUpAtOnce{Queue: testConfig.Jobs}, jobHandlers(testConfig, testWebhooks, time.Now))
	})

	res := put(t, server, tg.links(t, org, b.ID).URL, archive)

	if want := `{"error":"internal error"}` + "\n"; res.status != http.StatusInternalServerError || string(res.body) != want {
		t.Fatalf("answer = %d %s, want 500 %s", res.status, res.body, want)
	}
}

func TestABucketThatIsGoneFreesItsLocationWhileTheRemovalFromOneRefusingItsKeysIsRetried(t *testing.T) {
	ctx := context.Background()
	server, org, place := newServer(t), newTenant(t), s3test.NewBucket(t)
	tg := newTarget(t, server, org)
	gone, refusing := declareLocation(t, nil, place), declareLocation(t, nil, s3test.NewBucket(t))
	tg.storeAt(t, server, org, gone)
	tg.storeAt(t, server, org, refusing)
	wrong := location.CredentialPairs{API: &location.Credentials{AccessKeyID: place.AccessKeyID, SecretAccessKey: "wrong-secret"}}
	if _, err := location.SetCredentials(ctx, testOwner.Locations(), nil, testOwner.Install(), refusing, wrong); err != nil {
		t.Fatal(err)
	}
	if err := s3test.RemoveBucket(ctx, place); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { seedRows(t, "DELETE FROM api.jobs WHERE organization_id = $1::uuid", org.id) })
	wantStatus(t, call(t, http.MethodDelete, modelURL(server, tg.modelID), org.key, nil), http.StatusNoContent)

	drain(t)

	if err := location.Delete(ctx, testOwner.Locations(), gone); err != nil {
		t.Errorf("deleting the location whose bucket is gone = %v, want none", err)
	}
	if err := location.Delete(ctx, testOwner.Locations(), refusing); !errors.Is(err, location.ErrInUse) {
		t.Errorf("deleting the location refusing its keys = %v, want it still in use", err)
	}
}
