package devices

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/log/logtest"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/keys/transit"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
)

func TestAnEncryptedBuildDownloadsIdenticalToTheOriginalWholeAndResumedFromTheMiddle(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := bigArchive(t, 6*mib+100)
	link := downloadLink(server, org, storedBuild(t, org, archive))
	middle := 3*mib + 7
	req := request(t, http.MethodGet, link)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-", middle))

	whole, rest := get(t, link), send(t, req)

	wantBuild(t, whole, archive)
	wantStatus(t, rest, http.StatusPartialContent)
	if !bytes.Equal(rest.body, archive[middle:]) {
		t.Fatalf("resumed %d bytes, want the last %d of the build", len(rest.body), len(archive)-middle)
	}
}

func TestAnEncryptedBuildDownloadsIdenticalAfterTheMasterKeyIsRotatedAndItsOldVersionsRetiredWithoutRewritingItsFile(t *testing.T) {
	ctx := context.Background()
	cfg := testConfig
	var key transit.Config
	cfg.Keys, key = transittest.NewKeys(t)
	server, org := newServerWith(t, cfg), newTenant(t)
	archive := newArchive()
	s := storedBuildWith(t, cfg.Keys, org, archive)
	before := storedObject(t, org, s)
	if err := transittest.Rotate(key); err != nil {
		t.Fatal(err)
	}
	rewrapOwn := func(ctx context.Context, wrapped string) (string, error) {
		if wrapped != s.build.DataKey {
			return wrapped, nil
		}
		return cfg.Keys.Rewrap(ctx, wrapped)
	}
	if _, err := testOwner.RewrapKeys(ctx, rewrapOwn); err != nil {
		t.Fatal(err)
	}
	if err := transittest.RetireOldVersions(key); err != nil {
		t.Fatal(err)
	}

	res := get(t, downloadLink(server, org, s))

	wantBuild(t, res, archive)
	if after := storedObject(t, org, s); !bytes.Equal(after, before) {
		t.Fatalf("stored object changed from %d to %d bytes, want it untouched", len(before), len(after))
	}
}

func objectKey(org tenant, s stored) string {
	return model.OrganizationPrefix(org.id) + "versions/" + s.file.VersionID + "/build/" + s.build.Object
}

func storedObject(t *testing.T, org tenant, s stored) []byte {
	t.Helper()
	r, err := testBucket.Get(context.Background(), objectKey(org, s), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	object, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return object
}

func TestABuildStoredInPlaintextBeforeEncryptionStillDownloadsAsItIs(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	s := storedBuildWith(t, transittest.BeforeEncryption{}, org, archive)

	res := get(t, downloadLink(server, org, s))

	wantBuild(t, res, archive)
	if !bytes.Equal(storedObject(t, org, s), archive) {
		t.Fatal("the stored object is not the plaintext build this test is about")
	}
}

func TestAnEncryptedBuildWhoseDataKeyCannotBeUnwrappedIsRefusedAndTheReasonLogged(t *testing.T) {
	cfg := testConfig
	var key transit.Config
	cfg.Keys, key = transittest.NewKeys(t)
	org := newTenant(t)
	s := storedBuildWith(t, cfg.Keys, org, newArchive())
	logs := logtest.NewRecorder()
	cfg.Logs = logs
	if err := transittest.Delete(key); err != nil {
		t.Fatal(err)
	}

	res := get(t, downloadLink(newServerWith(t, cfg), org, s))

	wantRefusal(t, res, http.StatusInternalServerError, "internal error")
	if failures := loggedFailures(logs); len(failures) != 1 || !strings.Contains(failures[0], "transit decrypt/") {
		t.Fatalf("logged failures %q, want one naming transit decrypt/", failures)
	}
}

func loggedFailures(logs *logtest.Recorder) []string {
	var failures []string
	for _, records := range logs.Result() {
		for _, r := range records {
			if r.Body.AsString() != "request failed" {
				continue
			}
			for _, kv := range r.Attributes {
				if kv.Key == "error" {
					failures = append(failures, kv.Value.AsString())
				}
			}
		}
	}
	return failures
}
