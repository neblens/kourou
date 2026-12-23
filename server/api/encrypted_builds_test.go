package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
)

func TestAStoredBuildsObjectInTheBucketDoesNotContainThePlaintext(t *testing.T) {
	ctx := context.Background()
	server, org := newServer(t), newTenant(t)
	tg := newTarget(t, server, org)
	archive := bigArchive(t, 6*mib)
	links := tg.start(t, org.key, archive)
	wantStatus(t, chunk(t, server, links.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)
	wantStatus(t, chunk(t, server, links.URL, 5*mib, len(archive), archive[5*mib:]), http.StatusCreated)

	objects := objectsUnder(t, tg.prefix)

	if len(objects) != 1 {
		t.Fatalf("objects = %q, want the build's one", objects)
	}
	body, err := testBucket.Get(ctx, objects[0], 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = body.Close() }()
	stored, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []int{0, 5 * mib, len(archive) - 64} {
		if bytes.Contains(stored, archive[at:at+64]) {
			t.Fatalf("the stored object holds the plaintext's bytes %d to %d", at, at+63)
		}
	}
}

func TestAVersionShowsWhetherEachBuildIsEncryptedAndNeverItsKey(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	cfg := testConfig
	cfg.Keys = transittest.BeforeEncryption{}
	tg := newTarget(t, server, org)
	var want []any
	for _, tt := range []struct {
		server       *httptest.Server
		quantization string
		encrypted    bool
	}{
		{newServerWith(t, cfg), "fp32", false},
		{server, "int8", true},
	} {
		res, content := startPair(t, buildTarget(tt.server, org, tg.modelID, tg.versionID), org.key, "onnxruntime", tt.quantization)
		wantStatus(t, res, http.StatusCreated)
		links := decode[pendingUpload](t, res)
		res = put(t, tt.server, links.URL, content)
		wantStatus(t, res, http.StatusCreated)
		stored := decode[map[string]any](t, res)
		build := map[string]any{"id": links.ID, "runtime": "onnxruntime", "quantization": tt.quantization, "size": float64(len(content)), "sha256": checksum(content), "created_at": stored["created_at"], "location": "default", "encrypted": tt.encrypted}
		if !reflect.DeepEqual(stored, build) {
			t.Errorf("stored build = %v, want %v", stored, build)
		}
		want = append(want, build)
	}

	res := call(t, http.MethodGet, versionURL(server, tg.modelID, tg.versionID), org.key, nil)

	wantStatus(t, res, http.StatusOK)
	if got := decode[map[string]any](t, res)["builds"]; !reflect.DeepEqual(got, want) {
		t.Fatalf("builds = %v, want %v", got, want)
	}
}
