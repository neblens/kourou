package api

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/model"
)

func TestPutWithAnInvalidLinkIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID, otherModelID := newModel(t, server, org.key, "detector"), newModel(t, server, org.key, "classifier")
	archive := newArchive()
	builds := buildTarget(server, org, modelID, createVersion(t, server, org.key, modelID, "v1").ID)
	links, otherBuild := builds.start(t, org.key, archive), builds.start(t, org.key, archive)
	sibling := buildTarget(server, org, modelID, createVersion(t, server, org.key, modelID, "v2").ID).start(t, org.key, archive)
	elsewhere := buildTarget(server, org, otherModelID, createVersion(t, server, org.key, otherModelID, "v1").ID).start(t, org.key, archive)
	tests := []struct {
		name string
		link string
	}{
		{"tampered signature", withParam(t, links.URL, "signature", strings.Repeat("0", 64))},
		{"changed expiry", withParam(t, links.URL, "expires", strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 10))},
		{"past expiry", newLinks(testLinkKey, uploadPurpose).url("", model.FileRef{ModelID: modelID, VersionID: builds.versionID, BuildID: links.ID}, time.Now().Add(-time.Minute))},
		{"signed for another version", withQueryOf(sibling.URL, links.URL)},
		{"signed for another model", withQueryOf(elsewhere.URL, links.URL)},
		{"signed for another build", withQueryOf(otherBuild.URL, links.URL)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := put(t, server, tt.link, archive)

			wantStatus(t, res, http.StatusForbidden)
			if reason := decode[struct{ Error string }](t, res).Error; reason != "invalid or expired link" {
				t.Fatalf("reason = %q, want %q", reason, "invalid or expired link")
			}
		})
	}
	if objects := objectsUnder(t, "orgs/"+org.id+"/"); len(objects) != 0 {
		t.Fatalf("objects = %v, want none", objects)
	}
}

func TestUploadOverTheConcurrencyCapIsAskedToRetry(t *testing.T) {
	full := routes{uploads: make(chan struct{}), uploadLinks: newLinks(testLinkKey, uploadPurpose)}
	f := model.FileRef{ModelID: uuid.NewV7().String(), VersionID: uuid.NewV7().String(), BuildID: uuid.NewV7().String()}
	req := httptest.NewRequest(http.MethodPut, full.uploadLinks.url("", f, time.Now().Add(time.Hour)), nil)
	req.SetPathValue("model_id", f.ModelID)
	req.SetPathValue("version_id", f.VersionID)
	req.SetPathValue("build_id", f.BuildID)
	res := httptest.NewRecorder()

	requireSignedLink(full.uploadLinks, full.receiveChunk).ServeHTTP(res, req)

	if res.Code != http.StatusServiceUnavailable || res.Header().Get("Retry-After") != "10" || res.Body.String() != `{"error":"too many uploads in progress, retry later"}`+"\n" {
		t.Fatalf("answer = %d (Retry-After %q) %q, want 503 (Retry-After 10) with the busy reason", res.Code, res.Header().Get("Retry-After"), res.Body.String())
	}
}
