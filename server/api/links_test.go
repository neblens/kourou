package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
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
	links := startUpload(t, server, org.key, modelID, "v1", archive)
	sibling := startUpload(t, server, org.key, modelID, "v2", archive)
	elsewhere := startUpload(t, server, org.key, otherModelID, "v1", archive)
	stored := upload(t, server, org.key, modelID, "v3", archive)
	builds := buildTarget(server, org, modelID, stored.ID)
	build, otherBuild := builds.start(t, org.key, archive), builds.start(t, org.key, archive)
	withQueryOf := func(link, signed string) string {
		path, _, _ := strings.Cut(link, "?")
		_, query, _ := strings.Cut(signed, "?")
		return path + "?" + query
	}
	withParam := func(key, value string) string {
		tampered, err := url.Parse(links.URL)
		if err != nil {
			t.Fatal(err)
		}
		query := tampered.Query()
		query.Set(key, value)
		tampered.RawQuery = query.Encode()
		return tampered.String()
	}
	tests := []struct {
		name string
		link string
	}{
		{"tampered signature", withParam("signature", strings.Repeat("0", 64))},
		{"changed expiry", withParam("expires", strconv.FormatInt(time.Now().Add(24*time.Hour).Unix(), 10))},
		{"past expiry", newUploadLinks(testLinkKey).url(model.FileRef{ModelID: modelID, VersionID: links.ID}, time.Now().Add(-time.Minute))},
		{"signed for another version", withQueryOf(sibling.URL, links.URL)},
		{"signed for another model", withQueryOf(elsewhere.URL, links.URL)},
		{"signed for another build", withQueryOf(otherBuild.URL, build.URL)},
		{"a build link on its version's archive", withQueryOf("/models/"+modelID+"/versions/"+stored.ID+"/archive", build.URL)},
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
	if objects := objectsUnder(t, "orgs/"+org.id+"/"); len(objects) != 1 {
		t.Fatalf("objects = %v, want only the stored version's archive", objects)
	}
}

func TestUploadOverTheConcurrencyCapIsAskedToRetry(t *testing.T) {
	full := routes{uploads: make(chan struct{}), links: newUploadLinks(testLinkKey)}
	modelID, versionID := uuid.NewV7().String(), uuid.NewV7().String()
	req := httptest.NewRequest(http.MethodPut, full.links.url(model.FileRef{ModelID: modelID, VersionID: versionID}, time.Now().Add(time.Hour)), nil)
	req.SetPathValue("model_id", modelID)
	req.SetPathValue("version_id", versionID)
	res := httptest.NewRecorder()

	requireSignedLink(full.links, full.receiveChunk).ServeHTTP(res, req)

	if res.Code != http.StatusServiceUnavailable || res.Header().Get("Retry-After") != "10" || res.Body.String() != `{"error":"too many uploads in progress, retry later"}`+"\n" {
		t.Fatalf("answer = %d (Retry-After %q) %q, want 503 (Retry-After 10) with the busy reason", res.Code, res.Header().Get("Retry-After"), res.Body.String())
	}
}
