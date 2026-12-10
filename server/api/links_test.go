package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
	"github.com/neblens/kourou/server/common/links"
)

func signedFor(org tenant, purpose links.Purpose, f model.FileRef, expiresAt time.Time) string {
	return testSigner.URL("", links.Link{Purpose: purpose, OrganisationID: org.id, ServiceAccountID: org.serviceAccountID, File: f, ExpiresAt: expiresAt.Truncate(time.Second).UTC()})
}

func withParam(t *testing.T, link, key, value string) string {
	t.Helper()
	tampered, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	query := tampered.Query()
	query.Set(key, value)
	tampered.RawQuery = query.Encode()
	return tampered.String()
}

func withQueryOf(link, signed string) string {
	path, _, _ := strings.Cut(link, "?")
	_, query, _ := strings.Cut(signed, "?")
	return path + "?" + query
}

func wantInvalidLink(t *testing.T, res response) {
	t.Helper()
	wantRefusal(t, res, http.StatusForbidden, "invalid or expired link")
}

func TestPutWithAnInvalidLinkIsRefused(t *testing.T) {
	server := newServer(t)
	org, other := newTenant(t), newTenant(t)
	modelID, otherModelID := newModel(t, server, org.key, "detector"), newModel(t, server, org.key, "classifier")
	archive := newArchive()
	builds := buildTarget(server, org, modelID, createVersion(t, server, org.key, modelID, "v1").ID)
	upload, otherBuild := builds.start(t, org.key, archive), builds.start(t, org.key, archive)
	sibling := buildTarget(server, org, modelID, createVersion(t, server, org.key, modelID, "v2").ID).start(t, org.key, archive)
	elsewhere := buildTarget(server, org, otherModelID, createVersion(t, server, org.key, otherModelID, "v1").ID).start(t, org.key, archive)
	f := model.FileRef{ModelID: modelID, VersionID: builds.versionID, BuildID: upload.ID}
	tests := []struct {
		name string
		link string
	}{
		{"tampered signature", withParam(t, upload.URL, "signature", strings.Repeat("A", 3227))},
		{"changed expiry", withParam(t, upload.URL, "expires", strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 10))},
		{"changed service account", withParam(t, upload.URL, "account", other.serviceAccountID)},
		{"past expiry", signedFor(org, links.Upload, f, time.Now().Add(-time.Minute))},
		{"download link", signedFor(org, links.Download, f, time.Now().Add(time.Hour))},
		{"signed for another version", withQueryOf(sibling.URL, upload.URL)},
		{"signed for another model", withQueryOf(elsewhere.URL, upload.URL)},
		{"signed for another build", withQueryOf(otherBuild.URL, upload.URL)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantInvalidLink(t, put(t, server, tt.link, archive))
		})
	}
	if objects := objectsUnder(t, "orgs/"+org.id+"/"); len(objects) != 0 {
		t.Fatalf("objects = %v, want none", objects)
	}
}

func TestAnUploadChunkIsRefusedOnceItsServiceAccountIsWithdrawn(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := bigArchive(t, 6*mib)
	upload := newTarget(t, server, org).start(t, org.key, archive)
	wantStatus(t, chunk(t, server, upload.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)
	if err := serviceaccount.Withdraw(context.Background(), testOwner.ServiceAccounts(), org.id, org.serviceAccountID); err != nil {
		t.Fatal(err)
	}

	res := chunk(t, server, upload.URL, 5*mib, len(archive), archive[5*mib:])

	wantInvalidLink(t, res)
}

func TestUploadOverTheConcurrencyCapIsAskedToRetry(t *testing.T) {
	org := newTenant(t)
	full := routes{Config: testConfig, uploads: make(chan struct{}), verifier: testSigner.Verifier(testConfig.ActiveServiceAccounts)}
	f := model.FileRef{ModelID: uniqueName(), VersionID: uniqueName(), BuildID: uniqueName()}
	req := httptest.NewRequest(http.MethodPut, signedFor(org, links.Upload, f, time.Now().Add(time.Hour)), nil)
	req.SetPathValue("model_id", f.ModelID)
	req.SetPathValue("version_id", f.VersionID)
	req.SetPathValue("build_id", f.BuildID)
	res := httptest.NewRecorder()

	full.requireUploadLink(full.receiveChunk).ServeHTTP(res, req)

	if res.Code != http.StatusServiceUnavailable || res.Header().Get("Retry-After") != "10" || res.Body.String() != `{"error":"too many uploads in progress, retry later"}`+"\n" {
		t.Fatalf("answer = %d (Retry-After %q) %q, want 503 (Retry-After 10) with the busy reason", res.Code, res.Header().Get("Retry-After"), res.Body.String())
	}
}
