package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
)

func TestAStoredBuildsObjectInTheBucketDoesNotContainThePlaintext(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig
	cfg.Keys, _ = transittest.NewKeys(t)
	server, org := newServerWith(t, cfg), newTenant(t)
	tg := newTarget(t, server, org)
	archive := bigArchive(t, 6*mib)
	links := tg.start(t, org.key, archive)
	wantStatus(t, chunk(t, server, links.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)
	wantStatus(t, chunk(t, server, links.URL, 5*mib, len(archive), archive[5*mib:]), http.StatusCreated)

	objects := objectsUnder(t, tg.prefix)

	if len(objects) != 1 {
		t.Fatalf("objects = %q, want the build's one", objects)
	}
	body, err := testConfig.Storage.Get(ctx, objects[0], 0)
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
