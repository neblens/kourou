package api

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/domain/model"
)

type fileProgress struct {
	Size     int64 `json:"size"`
	Received int64 `json:"received"`
}

type uploadStatus struct {
	ID              string       `json:"id"`
	State           string       `json:"state"`
	UploadExpiresAt time.Time    `json:"upload_expires_at"`
	Config          fileProgress `json:"config"`
	Weights         fileProgress `json:"weights"`
	ConfigURL       string       `json:"config_url"`
	WeightsURL      string       `json:"weights_url"`
	ExpiresAt       time.Time    `json:"expires_at"`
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

func bigVersion(t *testing.T, weightsSize int) version {
	t.Helper()
	v := newVersion()
	v.weights = make([]byte, weightsSize)
	if _, err := rand.Read(v.weights); err != nil {
		t.Fatal(err)
	}
	return v
}

func cutChunk(t *testing.T, server *httptest.Server, link, contentRange string, length int, sent []byte) (int, string) {
	t.Helper()
	host := strings.TrimPrefix(server.URL, "http://")
	conn, err := net.Dial("tcp", host)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_, err = fmt.Fprintf(conn, "PUT %s HTTP/1.1\r\nHost: %s\r\nContent-Range: %s\r\nContent-Length: %d\r\n\r\n%s", link, host, contentRange, length, sent)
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
	return res.StatusCode, body.Error
}

func TestCutChunkIsResumedFromTheReceivedBytesThroughFreshLinks(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := bigVersion(t, 13*mib)
	total := len(v.weights)
	links := startUpload(t, server, org.key, modelID, "v1", v)
	wantStatus(t, put(t, server, links.ConfigURL, v.config), http.StatusNoContent)
	first := chunk(t, server, links.WeightsURL, 0, total, v.weights[:5*mib])
	wantStatus(t, first, http.StatusNoContent)
	if got, want := first.header.Get("Range"), fmt.Sprintf("bytes=0-%d", 5*mib-1); got != want {
		t.Fatalf("Range = %q, want %q", got, want)
	}

	status, reason := cutChunk(t, server, links.WeightsURL, fmt.Sprintf("bytes %d-%d/%d", 5*mib, 11*mib-1, total), 6*mib, v.weights[5*mib:8*mib])

	if want := "weights: invalid upload: body cut off or unreadable"; status != http.StatusBadRequest || reason != want {
		t.Fatalf("cut chunk = %d %q, want %d %q", status, reason, http.StatusBadRequest, want)
	}
	res := call(t, http.MethodGet, uploadURL(server, modelID, links.ID), org.key, nil)
	wantStatus(t, res, http.StatusOK)
	got := decode[uploadStatus](t, res)
	want := uploadStatus{ID: links.ID, State: "uploading", UploadExpiresAt: got.UploadExpiresAt, Config: fileProgress{int64(len(v.config)), int64(len(v.config))}, Weights: fileProgress{int64(total), 5 * mib}, ConfigURL: got.ConfigURL, WeightsURL: got.WeightsURL, ExpiresAt: got.ExpiresAt}
	if got != want || !got.UploadExpiresAt.Equal(links.UploadExpiresAt) || !got.ExpiresAt.After(time.Now()) || got.WeightsURL == "" {
		t.Fatalf("status = %+v, want %+v expiring at %v, with fresh links", got, want, links.UploadExpiresAt)
	}
	resumed := int(got.Weights.Received)
	wantStatus(t, chunk(t, server, got.WeightsURL, resumed, total, v.weights[resumed:11*mib]), http.StatusNoContent)
	wantStatus(t, chunk(t, server, got.WeightsURL, 11*mib, total, v.weights[11*mib:]), http.StatusCreated)
	if fetched := call(t, http.MethodGet, server.URL+"/models/"+modelID+"/versions/"+links.ID+"/weights", org.key, nil); !bytes.Equal(fetched.body, v.weights) {
		t.Fatalf("fetched %d bytes, want the %d sent byte for byte", len(fetched.body), total)
	}
}

func TestMalformedChunksAreRefusedAndChangeNothing(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := bigVersion(t, 13*mib)
	links := startUpload(t, server, org.key, modelID, "v1", v)
	lengthMismatch := chunkRequest(t, server, links.ConfigURL, 0, len(v.config), v.config[:len(v.config)-1])
	lengthMismatch.Header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(v.config)-1, len(v.config)))
	noRange := chunkRequest(t, server, links.ConfigURL, 0, len(v.config), v.config)
	noRange.Header.Del("Content-Range")
	trailing := chunkRequest(t, server, links.ConfigURL, 0, len(v.config), v.config)
	trailing.Header.Set("Content-Range", trailing.Header.Get("Content-Range")+", extra")
	signed := chunkRequest(t, server, links.ConfigURL, 0, len(v.config), v.config)
	signed.Header.Set("Content-Range", fmt.Sprintf("bytes +0-%d/%d", len(v.config)-1, len(v.config)))
	tests := []struct {
		name   string
		req    *http.Request
		reason string
	}{
		{"non-final chunk under 5 MiB", chunkRequest(t, server, links.WeightsURL, 0, len(v.weights), v.weights[:5*mib-1]), "weights: invalid upload: a chunk must be at most 5368709120 bytes, and at least 5242880 unless it ends the file"},
		{"total other than the declared size", chunkRequest(t, server, links.ConfigURL, 0, len(v.config)+1, v.config), fmt.Sprintf("config: invalid upload: total must be the declared size %d", len(v.config))},
		{"Content-Length other than the range length", lengthMismatch, "invalid request: Content-Length must equal the range length"},
		{"no Content-Range", noRange, "invalid request: Content-Range must be bytes start-end/total"},
		{"data after the Content-Range", trailing, "invalid request: Content-Range must be bytes start-end/total"},
		{"signed Content-Range", signed, "invalid request: Content-Range must be bytes start-end/total"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := send(t, tt.req)

			wantStatus(t, res, http.StatusBadRequest)
			if reason := decode[struct{ Error string }](t, res).Error; reason != tt.reason {
				t.Fatalf("reason = %q, want %q", reason, tt.reason)
			}
		})
	}
	got := decode[uploadStatus](t, call(t, http.MethodGet, uploadURL(server, modelID, links.ID), org.key, nil))
	if got.Config.Received != 0 || got.Weights.Received != 0 {
		t.Fatalf("received = %d config, %d weights, want 0 and 0", got.Config.Received, got.Weights.Received)
	}
}

func TestChunkAtAnotherOffsetThanTheReceivedBytesIsRefusedNamingTheNextByte(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := bigVersion(t, 6*mib)
	links := startUpload(t, server, org.key, modelID, "v1", v)
	wantStatus(t, chunk(t, server, links.WeightsURL, 0, len(v.weights), v.weights[:5*mib]), http.StatusNoContent)

	res := chunk(t, server, links.WeightsURL, 0, len(v.weights), v.weights[:mib])

	wantStatus(t, res, http.StatusConflict)
	if reason, want := decode[struct{ Error string }](t, res).Error, "weights: wrong offset: next expected byte is 5242880"; reason != want {
		t.Fatalf("reason = %q, want %q", reason, want)
	}
}

func TestFileWithAWrongChecksumRestartsFromByteZero(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := bigVersion(t, 5*mib+1024)
	links := startUpload(t, server, org.key, modelID, "v1", v)
	wantStatus(t, chunk(t, server, links.WeightsURL, 0, len(v.weights), v.weights[:5*mib]), http.StatusNoContent)

	res := chunk(t, server, links.WeightsURL, 5*mib, len(v.weights), bytes.Repeat([]byte("x"), 1024))

	wantStatus(t, res, http.StatusUnprocessableEntity)
	if reason := decode[struct{ Error string }](t, res).Error; !strings.Contains(reason, "weights") || !strings.Contains(reason, "damaged") {
		t.Fatalf("reason = %q, want it to name weights as damaged", reason)
	}
	if got := decode[uploadStatus](t, call(t, http.MethodGet, uploadURL(server, modelID, links.ID), org.key, nil)); got.Weights.Received != 0 {
		t.Fatalf("weights received = %d, want 0", got.Weights.Received)
	}
	if objects := objectsUnder(t, versionPrefix(org, links.ID)); len(objects) != 0 {
		t.Fatalf("objects left = %v, want none", objects)
	}
	wantStatus(t, put(t, server, links.WeightsURL, v.weights), http.StatusNoContent)
}

func TestCancelledUploadRefusesChunksAndLeavesNothingInTheBucket(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := newVersion()
	links := startUpload(t, server, org.key, modelID, "v1", v)
	wantStatus(t, put(t, server, links.ConfigURL, v.config), http.StatusNoContent)

	wantStatus(t, call(t, http.MethodDelete, uploadURL(server, modelID, links.ID), org.key, nil), http.StatusNoContent)

	for name, res := range map[string]response{
		"chunk":  put(t, server, links.WeightsURL, v.weights),
		"status": call(t, http.MethodGet, uploadURL(server, modelID, links.ID), org.key, nil),
	} {
		t.Run(name, func(t *testing.T) { wantCancelled(t, res) })
	}
	drain(t)
	wantEmptyBucket(t, versionPrefix(org, links.ID))
}

func TestUploadStaysResumableForItsLifetime(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	tests := []struct {
		name     string
		lifetime any
		want     time.Duration
	}{
		{"default", nil, 24 * time.Hour},
		{"chosen", 3600, time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := startRequest("v1", newVersion())
			if tt.lifetime != nil {
				body["upload_lifetime"] = tt.lifetime
			}
			before := time.Now()

			res := call(t, http.MethodPost, server.URL+"/models/"+modelID+"/versions", org.key, body)

			wantStatus(t, res, http.StatusCreated)
			got := decode[pendingUpload](t, res).UploadExpiresAt
			if got.Before(before.Add(tt.want-time.Second)) || got.After(time.Now().Add(tt.want)) {
				t.Fatalf("upload_expires_at = %v, want %v from now", got, tt.want)
			}
		})
	}
}

func TestSweepCancelsOnlyUploadsPastTheirLifetime(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	v := newVersion()
	hourLong := startRequest("expired", v)
	hourLong["upload_lifetime"] = 3600
	res := call(t, http.MethodPost, server.URL+"/models/"+modelID+"/versions", org.key, hourLong)
	wantStatus(t, res, http.StatusCreated)
	expired, kept := decode[pendingUpload](t, res), startUpload(t, server, org.key, modelID, "kept", v)
	wantStatus(t, put(t, server, expired.ConfigURL, v.config), http.StatusNoContent)

	if err := testConfig.Models.CancelExpired(context.Background(), time.Now().Add(2*time.Hour)); err != nil {
		t.Fatalf("CancelExpired = %v", err)
	}
	drain(t)

	wantStatus(t, call(t, http.MethodGet, uploadURL(server, modelID, expired.ID), org.key, nil), http.StatusGone)
	wantEmptyBucket(t, versionPrefix(org, expired.ID))
	if got := decode[uploadStatus](t, call(t, http.MethodGet, uploadURL(server, modelID, kept.ID), org.key, nil)); got.State != "uploading" {
		t.Fatalf("kept state = %q, want uploading", got.State)
	}
	if unfinished := unfinishedUploadsUnder(t, versionPrefix(org, kept.ID)); len(unfinished) != 2 {
		t.Fatalf("kept unfinished uploads = %v, want both files", unfinished)
	}
}

func TestDeclaredSizeOverTheOrganisationCapIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	tests := []struct {
		name   string
		field  string
		size   int
		reason string
	}{
		{"config", "config_size", testMaxConfigSize + 1, "config: file too large: larger than 1048576 bytes"},
		{"weights", "weights_size", testMaxWeightsSize + 1, "weights: file too large: larger than 33554432 bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := startRequest("v1", newVersion())
			body[tt.field] = tt.size

			res := call(t, http.MethodPost, server.URL+"/models/"+modelID+"/versions", org.key, body)

			wantStatus(t, res, http.StatusRequestEntityTooLarge)
			if reason := decode[struct{ Error string }](t, res).Error; reason != tt.reason {
				t.Fatalf("reason = %q, want %q", reason, tt.reason)
			}
		})
	}
}

type failStoreOnce struct {
	model.Repository
	failed bool
}

func (r *failStoreOnce) StoreFile(ctx context.Context, versionID, file string, size int64, object string) (model.Version, error) {
	if !r.failed {
		r.failed = true
		return model.Version{}, errors.New("database unreachable")
	}
	return r.Repository.StoreFile(ctx, versionID, file, size, object)
}

func TestFileWhoseStoringFailedIsStoredWithoutResendingIt(t *testing.T) {
	repo := &failStoreOnce{Repository: testConfig.Models}
	cfg := testConfig
	cfg.Models = repo
	server := newServerWith(t, cfg)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	tests := []struct {
		name   string
		retry  func(t *testing.T, links pendingUpload, v version) response
		status int
	}{
		{"by sending the last chunk again", func(t *testing.T, links pendingUpload, v version) response {
			return put(t, server, links.ConfigURL, v.config)
		}, http.StatusNoContent},
		{"by asking the upload status", func(t *testing.T, links pendingUpload, _ version) response {
			return call(t, http.MethodGet, uploadURL(server, modelID, links.ID), org.key, nil)
		}, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo.failed = false
			v := newVersion()
			links := startUpload(t, server, org.key, modelID, tt.name, v)
			wantStatus(t, put(t, server, links.ConfigURL, v.config), http.StatusInternalServerError)

			wantStatus(t, tt.retry(t, links, v), tt.status)

			wantStatus(t, put(t, server, links.WeightsURL, v.weights), http.StatusCreated)
			if fetched := call(t, http.MethodGet, server.URL+"/models/"+modelID+"/versions/"+links.ID+"/config", org.key, nil); !bytes.Equal(fetched.body, v.config) {
				t.Fatalf("fetched config %q, want %q", fetched.body, v.config)
			}
		})
	}
}

type cancelDuring struct {
	model.Storage
	step   string
	cancel func(context.Context) error
}

func (s *cancelDuring) PutPart(ctx context.Context, key, uploadID string, part int, r io.Reader, size int64) (string, error) {
	if s.step == "before its part is stored" {
		if err := s.cancel(ctx); err != nil {
			return "", err
		}
	}
	etag, err := s.Storage.PutPart(ctx, key, uploadID, part, r, size)
	if err != nil || s.step != "after its part is stored" {
		return etag, err
	}
	return etag, s.cancel(ctx)
}

func (s *cancelDuring) CompleteUpload(ctx context.Context, key, uploadID string, etags []string) error {
	if err := s.Storage.CompleteUpload(ctx, key, uploadID, etags); err != nil || s.step != "after its file is completed" {
		return err
	}
	return s.cancel(ctx)
}

type cancelBeforeProgressIsRead struct {
	model.Repository
	storage *cancelDuring
}

func (r cancelBeforeProgressIsRead) Upload(ctx context.Context, versionID, file string) (model.Upload, error) {
	if r.storage.step == "before its progress is read" {
		if err := r.storage.cancel(ctx); err != nil {
			return model.Upload{}, err
		}
	}
	return r.Repository.Upload(ctx, versionID, file)
}

func TestChunkRacingACancelAnswersGoneAndLeavesNothingInTheBucket(t *testing.T) {
	storage := &cancelDuring{Storage: testConfig.Storage}
	cfg := testConfig
	cfg.Storage = storage
	cfg.Models = cancelBeforeProgressIsRead{Repository: testConfig.Models, storage: storage}
	server := newServerWith(t, cfg)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	wholeConfig := func(links pendingUpload, v version) response { return put(t, server, links.ConfigURL, v.config) }
	tests := []struct {
		step string
		send func(links pendingUpload, v version) response
	}{
		{"before its progress is read", wholeConfig},
		{"before its part is stored", wholeConfig},
		{"after its part is stored", func(links pendingUpload, v version) response {
			return chunk(t, server, links.WeightsURL, 0, len(v.weights), v.weights[:5*mib])
		}},
		{"after its file is completed", wholeConfig},
	}
	for _, tt := range tests {
		t.Run(tt.step, func(t *testing.T) {
			v := bigVersion(t, 6*mib)
			links := startUpload(t, server, org.key, modelID, tt.step, v)
			storage.step = tt.step
			storage.cancel = func(ctx context.Context) error {
				return model.Cancel(ctx, testConfig.Models, org.id, modelID, links.ID)
			}

			res := tt.send(links, v)
			drain(t)

			wantCancelled(t, res)
			wantEmptyBucket(t, versionPrefix(org, links.ID))
		})
	}
}

type staleStatus struct {
	model.Repository
}

func (r staleStatus) UploadStatus(ctx context.Context, organisationID, modelID, versionID string) (model.UploadStatus, error) {
	s, err := r.Repository.UploadStatus(ctx, organisationID, modelID, versionID)
	s.State = model.StateUploading
	return s, err
}

func TestCancelThatRacesTheLastChunkOfAStoredVersionIsRefused(t *testing.T) {
	cfg := testConfig
	cfg.Models = staleStatus{testConfig.Models}
	server := newServerWith(t, cfg)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	stored := upload(t, server, org.key, modelID, "v1", newVersion())

	res := call(t, http.MethodDelete, uploadURL(server, modelID, stored.ID), org.key, nil)

	wantStatus(t, res, http.StatusConflict)
	if versions := listVersions(t, server, org.key, modelID); !reflect.DeepEqual(versions, []model.Version{stored}) {
		t.Fatalf("versions = %+v, want %+v still listed", versions, stored)
	}
}
