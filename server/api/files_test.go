package api

import (
	"context"
	"crypto/rand"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/storage"
)

type target struct {
	modelID    string
	versionID  string
	collection string
	request    func(content []byte) map[string]any
	prefix     string
}

func buildRequest(content []byte) map[string]any {
	return map[string]any{"runtime": "onnxruntime", "sha256": checksum(content), "size": len(content)}
}

func newTarget(t *testing.T, server *httptest.Server, org tenant) target {
	t.Helper()
	modelID := newModel(t, server, org.key, uniqueName())
	return buildTarget(server, org, modelID, createVersion(t, server, org.key, modelID, "v1").ID)
}

func storeBuild(t *testing.T, server *httptest.Server, org tenant, modelID string, content []byte) model.Build {
	t.Helper()
	tg := buildTarget(server, org, modelID, createVersion(t, server, org.key, modelID, uniqueName()).ID)
	return decode[model.Build](t, tg.upload(t, server, org.key, content))
}

func buildTarget(server *httptest.Server, org tenant, modelID, versionID string) target {
	builds := versionURL(server, modelID, versionID) + "/builds"
	started := 0
	return target{
		modelID:    modelID,
		versionID:  versionID,
		collection: builds,
		request: func(content []byte) map[string]any {
			pair := started % (len(runtimes) * len(quantizations))
			body := buildPair(runtimes[pair/len(quantizations)], quantizations[pair%len(quantizations)], content)
			started++
			return body
		},
		prefix: "orgs/" + org.id + "/versions/" + versionID + "/",
	}
}

func (tg target) start(t *testing.T, key string, content []byte) pendingUpload {
	t.Helper()
	res := call(t, http.MethodPost, tg.collection, key, tg.request(content))
	wantStatus(t, res, http.StatusCreated)
	return decode[pendingUpload](t, res)
}

func (tg target) upload(t *testing.T, server *httptest.Server, key string, content []byte) response {
	t.Helper()
	res := put(t, server, tg.start(t, key, content).URL, content)
	wantStatus(t, res, http.StatusCreated)
	return res
}

func (tg target) resource(id string) string {
	return tg.collection + "/" + id
}

func (tg target) uploadURL(id string) string {
	return tg.resource(id) + "/upload"
}

func storedFile(t *testing.T, org tenant, tg target, buildID string) []byte {
	t.Helper()
	ctx := context.Background()
	d, err := model.Open(ctx, untagged{testConfig.Models}, storage.NewReaderResolver(testBucket, testPlaces, testConfig.Keys), testConfig.Keys, org.id, model.FileRef{ModelID: tg.modelID, VersionID: tg.versionID, BuildID: buildID})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.Body.Close() }()
	stored, err := io.ReadAll(d.Body)
	if err != nil {
		t.Fatal(err)
	}
	return stored
}

type untagged struct{ model.BuildReader }

func (u untagged) TaggedBuild(ctx context.Context, organizationID string, f model.FileRef) (model.TaggedBuild, error) {
	b, err := u.Build(ctx, organizationID, f)
	return model.TaggedBuild{Build: b}, err
}

type uploadStatus struct {
	ID              string    `json:"id"`
	State           string    `json:"state"`
	UploadExpiresAt time.Time `json:"upload_expires_at"`
	Size            int64     `json:"size"`
	Received        int64     `json:"received"`
	URL             string    `json:"url"`
	ExpiresAt       time.Time `json:"expires_at"`
}

func wantCanceled(t *testing.T, res response) {
	t.Helper()
	if res.status != http.StatusGone || string(res.body) != `{"error":"upload canceled"}`+"\n" {
		t.Fatalf("answer = %d %s, want 410 upload canceled", res.status, res.body)
	}
}

func wantEmptyBucket(t *testing.T, prefix string) {
	t.Helper()
	if left := filesIn(t, testS3.Bucket, prefix); len(left) != 0 {
		t.Fatalf("left in the bucket = %v, want nothing", left)
	}
}

func bigArchive(t *testing.T, size int) []byte {
	t.Helper()
	archive := make([]byte, size)
	if _, err := rand.Read(archive); err != nil {
		t.Fatal(err)
	}
	return archive
}
