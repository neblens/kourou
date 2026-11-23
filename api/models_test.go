package api

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/domain/model"
)

func TestRegisteredModelIsListedWithNoVersion(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)

	res := call(t, http.MethodPost, server.URL+"/models", org.key, map[string]string{"name": "Object detector"})

	wantStatus(t, res, http.StatusCreated)
	registered := decode[model.Model](t, res)
	if registered.ID == "" || registered.Name != "Object detector" || registered.CreatedAt.IsZero() {
		t.Fatalf("registered = %+v, want an ID, the name sent and a creation time", registered)
	}
	if models := decode[[]model.Model](t, call(t, http.MethodGet, server.URL+"/models", org.key, nil)); !reflect.DeepEqual(models, []model.Model{registered}) {
		t.Fatalf("models = %+v, want [%+v]", models, registered)
	}
	versions := call(t, http.MethodGet, server.URL+"/models/"+registered.ID+"/versions", org.key, nil)
	wantStatus(t, versions, http.StatusOK)
	if got := strings.TrimSpace(string(versions.body)); got != "[]" {
		t.Fatalf("versions = %s, want []", got)
	}
}

func TestVersionIsListedOnlyOnceBothFilesAreStored(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := newVersion()
	links := startUpload(t, server, org.key, modelID, "v1", v)

	wantStatus(t, put(t, server, links.ConfigURL, v.config), http.StatusNoContent)
	if versions := listVersions(t, server, org.key, modelID); len(versions) != 0 {
		t.Fatalf("versions after the config alone = %+v, want none", versions)
	}
	res := put(t, server, links.WeightsURL, v.weights)

	wantStatus(t, res, http.StatusCreated)
	stored := decode[model.Version](t, res)
	want := model.Version{ID: links.ID, Name: "v1", ConfigSize: int64(len(v.config)), ConfigSHA256: checksum(v.config), WeightsSize: int64(len(v.weights)), WeightsSHA256: checksum(v.weights), CreatedAt: stored.CreatedAt}
	if stored != want {
		t.Fatalf("stored = %+v, want %+v", stored, want)
	}
	if versions := listVersions(t, server, org.key, modelID); !reflect.DeepEqual(versions, []model.Version{stored}) {
		t.Fatalf("versions = %+v, want [%+v]", versions, stored)
	}
}

func TestNamesAreNotUnique(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	firstModel := decode[model.Model](t, call(t, http.MethodPost, server.URL+"/models", org.key, map[string]string{"name": "detector"}))
	secondModel := decode[model.Model](t, call(t, http.MethodPost, server.URL+"/models", org.key, map[string]string{"name": "detector"}))

	first := upload(t, server, org.key, firstModel.ID, "v1", newVersion())
	second := upload(t, server, org.key, firstModel.ID, "v1", newVersion())

	if models := decode[[]model.Model](t, call(t, http.MethodGet, server.URL+"/models", org.key, nil)); !reflect.DeepEqual(models, []model.Model{firstModel, secondModel}) {
		t.Fatalf("models = %+v, want [%+v %+v]", models, firstModel, secondModel)
	}
	if versions := listVersions(t, server, org.key, firstModel.ID); !reflect.DeepEqual(versions, []model.Version{first, second}) {
		t.Fatalf("versions = %+v, want [%+v %+v]", versions, first, second)
	}
}

func TestModelsAreListedByName(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	zebra := decode[model.Model](t, call(t, http.MethodPost, server.URL+"/models", org.key, map[string]string{"name": "zebra"}))
	antelope := decode[model.Model](t, call(t, http.MethodPost, server.URL+"/models", org.key, map[string]string{"name": "antelope"}))

	models := decode[[]model.Model](t, call(t, http.MethodGet, server.URL+"/models", org.key, nil))

	if want := []model.Model{antelope, zebra}; !reflect.DeepEqual(models, want) {
		t.Fatalf("models = %+v, want %+v", models, want)
	}
}

func TestUploadedVersionIsFetchedByteIdentical(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := newVersion()
	stored := upload(t, server, org.key, modelID, "v1", v)

	for file, content := range map[string][]byte{"config": v.config, "weights": v.weights} {
		got := call(t, http.MethodGet, server.URL+"/models/"+modelID+"/versions/"+stored.ID+"/"+file, org.key, nil)

		wantStatus(t, got, http.StatusOK)
		if !bytes.Equal(got.body, content) || got.header.Get("Kourou-Sha256") != checksum(content) || got.header.Get("Content-Length") != strconv.Itoa(len(content)) {
			t.Fatalf("%s = %q (sha %s, length %s), want %q (sha %s, length %d)", file, got.body, got.header.Get("Kourou-Sha256"), got.header.Get("Content-Length"), content, checksum(content), len(content))
		}
	}
}

func TestHeadOnAFileAnswersItsHeadersOnly(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := newVersion()
	stored := upload(t, server, org.key, modelID, "v1", v)

	res := call(t, http.MethodHead, server.URL+"/models/"+modelID+"/versions/"+stored.ID+"/weights", org.key, nil)

	wantStatus(t, res, http.StatusOK)
	if len(res.body) != 0 || res.header.Get("Kourou-Sha256") != checksum(v.weights) || res.header.Get("Content-Length") != strconv.Itoa(len(v.weights)) {
		t.Fatalf("answer = %q (sha %s, length %s), want no body, sha %s, length %d", res.body, res.header.Get("Kourou-Sha256"), res.header.Get("Content-Length"), checksum(v.weights), len(v.weights))
	}
}

func TestDeletedVersionIsGone(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	kept := upload(t, server, org.key, modelID, "kept", newVersion())
	deleted := upload(t, server, org.key, modelID, "deleted", newVersion())

	wantStatus(t, call(t, http.MethodDelete, server.URL+"/models/"+modelID+"/versions/"+deleted.ID, org.key, nil), http.StatusNoContent)

	wantStatus(t, call(t, http.MethodGet, server.URL+"/models/"+modelID+"/versions/"+deleted.ID+"/weights", org.key, nil), http.StatusNotFound)
	wantStatus(t, call(t, http.MethodDelete, server.URL+"/models/"+modelID+"/versions/"+deleted.ID, org.key, nil), http.StatusNotFound)
	if versions := listVersions(t, server, org.key, modelID); !reflect.DeepEqual(versions, []model.Version{kept}) {
		t.Fatalf("versions = %+v, want only [%+v]", versions, kept)
	}
}

func TestPutWithAnInvalidLinkIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID, otherModelID := newModel(t, server, org.key, "detector"), newModel(t, server, org.key, "classifier")
	v := newVersion()
	links := startUpload(t, server, org.key, modelID, "v1", v)
	sibling := startUpload(t, server, org.key, modelID, "v2", v)
	elsewhere := startUpload(t, server, org.key, otherModelID, "v1", v)
	withQueryOf := func(link, signed string) string {
		path, _, _ := strings.Cut(link, "?")
		_, query, _ := strings.Cut(signed, "?")
		return path + "?" + query
	}
	withParam := func(key, value string) string {
		tampered, err := url.Parse(links.ConfigURL)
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
		{"past expiry", newUploadLinks(testAdminKey).url(modelID, links.ID, model.FileConfig, time.Now().Add(-time.Minute))},
		{"signed for another file", withQueryOf(links.WeightsURL, links.ConfigURL)},
		{"signed for another version", withQueryOf(sibling.ConfigURL, links.ConfigURL)},
		{"signed for another model", withQueryOf(elsewhere.ConfigURL, links.ConfigURL)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := put(t, server, tt.link, v.config)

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

func TestPutOfAStoredFileIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := newVersion()
	links := startUpload(t, server, org.key, modelID, "v1", v)
	wantStatus(t, put(t, server, links.ConfigURL, v.config), http.StatusNoContent)
	wantStatus(t, put(t, server, links.WeightsURL, v.weights), http.StatusCreated)

	res := put(t, server, links.ConfigURL, []byte(`{"model_type":"other"}`))

	wantStatus(t, res, http.StatusConflict)
	if got := call(t, http.MethodGet, server.URL+"/models/"+modelID+"/versions/"+links.ID+"/config", org.key, nil); !bytes.Equal(got.body, v.config) {
		t.Fatalf("config = %q, want %q", got.body, v.config)
	}
}

func TestPutWithAWrongChecksumIsRefusedAndCanBeRetried(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := newVersion()
	links := startUpload(t, server, org.key, modelID, "v1", v)

	res := put(t, server, links.WeightsURL, []byte("something else"))

	wantStatus(t, res, http.StatusUnprocessableEntity)
	if reason := decode[struct{ Error string }](t, res).Error; !strings.Contains(reason, "weights") || !strings.Contains(reason, "damaged") {
		t.Fatalf("reason = %q, want it to name weights as damaged", reason)
	}
	if objects := objectsUnder(t, "orgs/"+org.id+"/"); len(objects) != 0 {
		t.Fatalf("objects left = %v, want none", objects)
	}
	wantStatus(t, put(t, server, links.WeightsURL, v.weights), http.StatusNoContent)
}

func TestPutOfAConfigOverItsCapIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := newVersion()
	v.config = bytes.Repeat([]byte("a"), model.MaxConfigSize+1)
	links := startUpload(t, server, org.key, modelID, "v1", v)

	res := put(t, server, links.ConfigURL, v.config)

	wantStatus(t, res, http.StatusRequestEntityTooLarge)
	if reason, want := decode[struct{ Error string }](t, res).Error, "config: file too large: larger than 1048576 bytes"; reason != want {
		t.Fatalf("reason = %q, want %q", reason, want)
	}
	if objects := objectsUnder(t, "orgs/"+org.id+"/"); len(objects) != 0 {
		t.Fatalf("objects left = %v, want none", objects)
	}
	if versions := listVersions(t, server, org.key, modelID); len(versions) != 0 {
		t.Fatalf("versions = %+v, want none", versions)
	}
}

func TestTruncatedPutIsRefusedAsInvalid(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := newVersion()
	links := startUpload(t, server, org.key, modelID, "v1", v)
	host := strings.TrimPrefix(server.URL, "http://")
	conn, err := net.Dial("tcp", host)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	_, err = fmt.Fprintf(conn, "PUT %s HTTP/1.1\r\nHost: %s\r\nContent-Length: %d\r\n\r\n%s", links.WeightsURL, host, len(v.weights), v.weights[:len(v.weights)/2])
	if err == nil {
		err = conn.(*net.TCPConn).CloseWrite()
	}
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var body struct{ Error string }
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}

	if want := "weights: invalid upload: body cut off or unreadable"; res.StatusCode != http.StatusBadRequest || body.Error != want {
		t.Fatalf("answer = %d %q, want %d %q", res.StatusCode, body.Error, http.StatusBadRequest, want)
	}
	if objects := objectsUnder(t, "orgs/"+org.id+"/"); len(objects) != 0 {
		t.Fatalf("objects left = %v, want none", objects)
	}
}

func TestConcurrentPutsOfOneFileStoreOne(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := newVersion()
	links := startUpload(t, server, org.key, modelID, "v1", v)
	requests := []*http.Request{uploadRequest(t, server, links.ConfigURL, v.config), uploadRequest(t, server, links.ConfigURL, v.config)}
	statuses := make([]int, len(requests))
	errs := make([]error, len(requests))

	var wg sync.WaitGroup
	for i, req := range requests {
		wg.Go(func() {
			res, err := http.DefaultClient.Do(req)
			if err == nil {
				statuses[i] = res.StatusCode
				err = res.Body.Close()
			}
			errs[i] = err
		})
	}
	wg.Wait()

	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	slices.Sort(statuses)
	if want := []int{http.StatusNoContent, http.StatusConflict}; !slices.Equal(statuses, want) {
		t.Fatalf("statuses = %v, want %v", statuses, want)
	}
	if objects := objectsUnder(t, "orgs/"+org.id+"/"); len(objects) != 1 {
		t.Fatalf("objects = %v, want exactly one", objects)
	}
}

func TestInvalidUploadRequestsAreRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	sum := checksum([]byte("file"))
	tests := []struct {
		name string
		path string
		body map[string]string
	}{
		{"model name", "/models", map[string]string{"name": " detector"}},
		{"version name", "/models/" + modelID + "/versions", map[string]string{"name": "", "config_sha256": sum, "weights_sha256": sum}},
		{"checksum", "/models/" + modelID + "/versions", map[string]string{"name": "v1", "config_sha256": "abc", "weights_sha256": sum}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPost, server.URL+tt.path, org.key, tt.body)

			wantStatus(t, res, http.StatusBadRequest)
		})
	}
}

func TestStartingAnUploadOnAnUnknownModelIsNotFound(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t, server), newTenant(t, server)
	sum := checksum([]byte("file"))
	tests := []struct {
		name    string
		modelID string
	}{
		{"another organisation's", newModel(t, server, owner.key, "detector")},
		{"unknown", uuid.New().String()},
		{"malformed", "not-a-uuid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPost, server.URL+"/models/"+tt.modelID+"/versions", other.key, map[string]string{"name": "v1", "config_sha256": sum, "weights_sha256": sum})

			wantStatus(t, res, http.StatusNotFound)
		})
	}
}

func TestOtherOrganisationsOrMalformedIDsAnswerLikeMissingOnes(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t, server), newTenant(t, server)
	modelID := newModel(t, server, owner.key, "detector")
	stored := upload(t, server, owner.key, modelID, "v1", newVersion())
	missing := uuid.New().String()
	tests := []struct {
		name    string
		key     string
		method  string
		path    string
		missing string
	}{
		{"fetch another organisation's", other.key, http.MethodGet, "/models/" + modelID + "/versions/" + stored.ID + "/weights", "/models/" + missing + "/versions/" + missing + "/weights"},
		{"list another organisation's", other.key, http.MethodGet, "/models/" + modelID + "/versions", "/models/" + missing + "/versions"},
		{"delete another organisation's", other.key, http.MethodDelete, "/models/" + modelID + "/versions/" + stored.ID, "/models/" + missing + "/versions/" + missing},
		{"fetch a malformed version", owner.key, http.MethodGet, "/models/" + modelID + "/versions/not-a-uuid/weights", "/models/" + modelID + "/versions/" + missing + "/weights"},
		{"list a malformed model", owner.key, http.MethodGet, "/models/not-a-uuid/versions", "/models/" + missing + "/versions"},
		{"delete a malformed version", owner.key, http.MethodDelete, "/models/" + modelID + "/versions/not-a-uuid", "/models/" + modelID + "/versions/" + missing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := call(t, tt.method, server.URL+tt.path, tt.key, nil)
			want := call(t, tt.method, server.URL+tt.missing, tt.key, nil)

			if got.status != http.StatusNotFound || got.status != want.status || !bytes.Equal(got.body, want.body) {
				t.Fatalf("answer = %d %s, want 404 like the missing one's %d %s", got.status, got.body, want.status, want.body)
			}
		})
	}
	wantStatus(t, call(t, http.MethodGet, server.URL+"/models/"+modelID+"/versions/"+stored.ID+"/weights", owner.key, nil), http.StatusOK)
}

func TestVersionUnderAnotherModelIsNotFound(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID, otherModelID := newModel(t, server, org.key, "detector"), newModel(t, server, org.key, "classifier")
	stored := upload(t, server, org.key, modelID, "v1", newVersion())

	wantStatus(t, call(t, http.MethodGet, server.URL+"/models/"+otherModelID+"/versions/"+stored.ID+"/config", org.key, nil), http.StatusNotFound)
	wantStatus(t, call(t, http.MethodDelete, server.URL+"/models/"+otherModelID+"/versions/"+stored.ID, org.key, nil), http.StatusNotFound)

	wantStatus(t, call(t, http.MethodGet, server.URL+"/models/"+modelID+"/versions/"+stored.ID+"/config", org.key, nil), http.StatusOK)
}

func TestUploadOverTheConcurrencyCapIsAskedToRetry(t *testing.T) {
	full := routes{uploads: make(chan struct{}), links: newUploadLinks(testAdminKey)}
	modelID, versionID := uuid.New().String(), uuid.New().String()
	req := httptest.NewRequest(http.MethodPut, full.links.url(modelID, versionID, model.FileConfig, time.Now().Add(time.Hour)), nil)
	req.SetPathValue("model_id", modelID)
	req.SetPathValue("version_id", versionID)
	req.SetPathValue("file", model.FileConfig)
	res := httptest.NewRecorder()

	requireSignedLink(full.links, full.receiveFile).ServeHTTP(res, req)

	if res.Code != http.StatusServiceUnavailable || res.Header().Get("Retry-After") != "10" || res.Body.String() != `{"error":"too many uploads in progress, retry later"}`+"\n" {
		t.Fatalf("answer = %d (Retry-After %q) %q, want 503 (Retry-After 10) with the busy reason", res.Code, res.Header().Get("Retry-After"), res.Body.String())
	}
}
