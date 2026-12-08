package api

import (
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type target struct {
	modelID    string
	stored     int64
	collection string
	request    func(content []byte) map[string]any
	resource   func(id string) string
	file       string
	prefix     func(id string) string
}

func buildRequest(content []byte) map[string]any {
	return map[string]any{"runtime": "onnxruntime", "sha256": checksum(content), "size": len(content)}
}

var fileKinds = []struct {
	name   string
	target func(t *testing.T, server *httptest.Server, org tenant) target
}{
	{"archive", func(t *testing.T, server *httptest.Server, org tenant) target {
		modelID := newModel(t, server, org.key, "detector")
		versions := server.URL + "/models/" + modelID + "/versions"
		return target{
			modelID:    modelID,
			collection: versions,
			request:    func(content []byte) map[string]any { return startRequest("v1", content) },
			resource:   func(id string) string { return versions + "/" + id },
			file:       "archive",
			prefix:     func(id string) string { return versionPrefix(org, id) },
		}
	}},
	{"build", func(t *testing.T, server *httptest.Server, org tenant) target {
		modelID := newModel(t, server, org.key, "detector")
		archive := newArchive()
		tg := buildTarget(server, org, modelID, upload(t, server, org.key, modelID, "v1", archive).ID)
		tg.stored = int64(len(archive))
		return tg
	}},
}

func buildTarget(server *httptest.Server, org tenant, modelID, versionID string) target {
	builds := server.URL + "/models/" + modelID + "/versions/" + versionID + "/builds"
	runtimes, quantizations := []string{"onnxruntime", "litert", "executorch"}, []string{"fp32", "fp16", "int8", "int4"}
	started := 0
	return target{
		modelID:    modelID,
		collection: builds,
		request: func(content []byte) map[string]any {
			pair := started % (len(runtimes) * len(quantizations))
			body := buildPair(runtimes[pair/len(quantizations)], quantizations[pair%len(quantizations)], content)
			started++
			return body
		},
		resource: func(id string) string { return builds + "/" + id },
		file:     "file",
		prefix:   func(string) string { return versionPrefix(org, versionID) + "build/" },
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

func (tg target) uploadURL(id string) string {
	return tg.resource(id) + "/upload"
}

func (tg target) fileURL(id string) string {
	return tg.resource(id) + "/" + tg.file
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

func uploadURL(server *httptest.Server, modelID, versionID string) string {
	return server.URL + "/models/" + modelID + "/versions/" + versionID + "/upload"
}

func versionPrefix(org tenant, versionID string) string {
	return "orgs/" + org.id + "/versions/" + versionID + "/"
}

func wantCancelled(t *testing.T, res response) {
	t.Helper()
	if res.status != http.StatusGone || string(res.body) != `{"error":"upload cancelled"}`+"\n" {
		t.Fatalf("answer = %d %s, want 410 upload cancelled", res.status, res.body)
	}
}

func wantEmptyBucket(t *testing.T, prefix string) {
	t.Helper()
	if left := append(objectsUnder(t, prefix), unfinishedUploadsUnder(t, prefix)...); len(left) != 0 {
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
