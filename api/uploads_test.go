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
	archive := bigArchive(t, 13*mib)
	total := len(archive)
	links := startUpload(t, server, org.key, modelID, "v1", archive)
	first := chunk(t, server, links.URL, 0, total, archive[:5*mib])
	wantStatus(t, first, http.StatusNoContent)
	if got, want := first.header.Get("Range"), fmt.Sprintf("bytes=0-%d", 5*mib-1); got != want {
		t.Fatalf("Range = %q, want %q", got, want)
	}

	status, reason := cutChunk(t, server, links.URL, fmt.Sprintf("bytes %d-%d/%d", 5*mib, 11*mib-1, total), 6*mib, archive[5*mib:8*mib])

	if want := "invalid upload: body cut off or unreadable"; status != http.StatusBadRequest || reason != want {
		t.Fatalf("cut chunk = %d %q, want %d %q", status, reason, http.StatusBadRequest, want)
	}
	res := call(t, http.MethodGet, uploadURL(server, modelID, links.ID), org.key, nil)
	wantStatus(t, res, http.StatusOK)
	got := decode[uploadStatus](t, res)
	want := uploadStatus{ID: links.ID, State: "uploading", UploadExpiresAt: got.UploadExpiresAt, Size: int64(total), Received: 5 * mib, URL: got.URL, ExpiresAt: got.ExpiresAt}
	if got != want || !got.UploadExpiresAt.Equal(links.UploadExpiresAt) || !got.ExpiresAt.After(time.Now()) || got.URL == "" {
		t.Fatalf("status = %+v, want %+v expiring at %v, with a fresh link", got, want, links.UploadExpiresAt)
	}
	resumed := int(got.Received)
	wantStatus(t, chunk(t, server, got.URL, resumed, total, archive[resumed:11*mib]), http.StatusNoContent)
	wantStatus(t, chunk(t, server, got.URL, 11*mib, total, archive[11*mib:]), http.StatusCreated)
	if fetched := call(t, http.MethodGet, archiveURL(server, modelID, links.ID), org.key, nil); !bytes.Equal(fetched.body, archive) {
		t.Fatalf("fetched %d bytes, want the %d sent byte for byte", len(fetched.body), total)
	}
}

func TestMalformedChunksAreRefusedAndChangeNothing(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	archive := bigArchive(t, 13*mib)
	links := startUpload(t, server, org.key, modelID, "v1", archive)
	head := archive[:16]
	lengthMismatch := chunkRequest(t, server, links.URL, 0, len(archive), head[:len(head)-1])
	lengthMismatch.Header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(head)-1, len(archive)))
	noRange := chunkRequest(t, server, links.URL, 0, len(archive), head)
	noRange.Header.Del("Content-Range")
	trailing := chunkRequest(t, server, links.URL, 0, len(archive), head)
	trailing.Header.Set("Content-Range", trailing.Header.Get("Content-Range")+", extra")
	signed := chunkRequest(t, server, links.URL, 0, len(archive), head)
	signed.Header.Set("Content-Range", fmt.Sprintf("bytes +0-%d/%d", len(head)-1, len(archive)))
	tests := []struct {
		name   string
		req    *http.Request
		reason string
	}{
		{"non-final chunk under 5 MiB", chunkRequest(t, server, links.URL, 0, len(archive), archive[:5*mib-1]), "invalid upload: a chunk must be at most 5368709120 bytes, and at least 5242880 unless it ends the file"},
		{"total other than the declared size", chunkRequest(t, server, links.URL, 0, len(archive)+1, archive[:5*mib]), fmt.Sprintf("invalid upload: total must be the declared size %d", len(archive))},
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
	if got.Received != 0 {
		t.Fatalf("received = %d, want 0", got.Received)
	}
}

func TestChunkAtAnotherOffsetThanTheReceivedBytesIsRefusedNamingTheNextByte(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	archive := bigArchive(t, 6*mib)
	links := startUpload(t, server, org.key, modelID, "v1", archive)
	wantStatus(t, chunk(t, server, links.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)

	res := chunk(t, server, links.URL, 0, len(archive), archive[:mib])

	wantStatus(t, res, http.StatusConflict)
	if reason, want := decode[struct{ Error string }](t, res).Error, "wrong offset: next expected byte is 5242880"; reason != want {
		t.Fatalf("reason = %q, want %q", reason, want)
	}
}

func TestFileWithAWrongChecksumRestartsFromByteZero(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	archive := bigArchive(t, 5*mib+1024)
	links := startUpload(t, server, org.key, modelID, "v1", archive)
	wantStatus(t, chunk(t, server, links.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)

	res := chunk(t, server, links.URL, 5*mib, len(archive), bytes.Repeat([]byte("x"), 1024))

	wantStatus(t, res, http.StatusUnprocessableEntity)
	if reason := decode[struct{ Error string }](t, res).Error; !strings.Contains(reason, "damaged") {
		t.Fatalf("reason = %q, want it to name the archive as damaged", reason)
	}
	if got := decode[uploadStatus](t, call(t, http.MethodGet, uploadURL(server, modelID, links.ID), org.key, nil)); got.Received != 0 {
		t.Fatalf("received = %d, want 0", got.Received)
	}
	if objects := objectsUnder(t, versionPrefix(org, links.ID)); len(objects) != 0 {
		t.Fatalf("objects left = %v, want none", objects)
	}
	wantStatus(t, put(t, server, links.URL, archive), http.StatusCreated)
}

func TestCancelledUploadRefusesChunksAndLeavesNothingInTheBucket(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	archive := bigArchive(t, 6*mib)
	links := startUpload(t, server, org.key, modelID, "v1", archive)
	wantStatus(t, chunk(t, server, links.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)

	wantStatus(t, call(t, http.MethodDelete, uploadURL(server, modelID, links.ID), org.key, nil), http.StatusNoContent)

	for name, res := range map[string]response{
		"chunk":  chunk(t, server, links.URL, 5*mib, len(archive), archive[5*mib:]),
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
			body := startRequest("v1", newArchive())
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
	archive := bigArchive(t, 6*mib)
	hourLong := startRequest("expired", archive)
	hourLong["upload_lifetime"] = 3600
	res := call(t, http.MethodPost, server.URL+"/models/"+modelID+"/versions", org.key, hourLong)
	wantStatus(t, res, http.StatusCreated)
	expired, kept := decode[pendingUpload](t, res), startUpload(t, server, org.key, modelID, "kept", archive)
	wantStatus(t, chunk(t, server, expired.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)

	if err := testConfig.Models.CancelExpired(context.Background(), time.Now().Add(2*time.Hour)); err != nil {
		t.Fatalf("CancelExpired = %v", err)
	}
	drain(t)

	wantStatus(t, call(t, http.MethodGet, uploadURL(server, modelID, expired.ID), org.key, nil), http.StatusGone)
	wantEmptyBucket(t, versionPrefix(org, expired.ID))
	if got := decode[uploadStatus](t, call(t, http.MethodGet, uploadURL(server, modelID, kept.ID), org.key, nil)); got.State != "uploading" {
		t.Fatalf("kept state = %q, want uploading", got.State)
	}
	if unfinished := unfinishedUploadsUnder(t, versionPrefix(org, kept.ID)); len(unfinished) != 1 {
		t.Fatalf("kept unfinished uploads = %v, want its archive's", unfinished)
	}
}

func TestDeclaredSizeOverTheOrganisationCapIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	body := startRequest("v1", newArchive())
	body["size"] = testMaxArchiveSize + 1

	res := call(t, http.MethodPost, server.URL+"/models/"+modelID+"/versions", org.key, body)

	wantStatus(t, res, http.StatusRequestEntityTooLarge)
	if reason, want := decode[struct{ Error string }](t, res).Error, "file too large: larger than 33554432 bytes"; reason != want {
		t.Fatalf("reason = %q, want %q", reason, want)
	}
}

type failStoreOnce struct {
	model.Repository
	failed bool
}

func (r *failStoreOnce) StoreFile(ctx context.Context, versionID string, size int64, object string) (model.Version, error) {
	if !r.failed {
		r.failed = true
		return model.Version{}, errors.New("database unreachable")
	}
	return r.Repository.StoreFile(ctx, versionID, size, object)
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
		retry  func(t *testing.T, links pendingUpload, archive []byte) response
		status int
	}{
		{"by sending the last chunk again", func(t *testing.T, links pendingUpload, archive []byte) response {
			return put(t, server, links.URL, archive)
		}, http.StatusCreated},
		{"by asking the upload status", func(t *testing.T, links pendingUpload, _ []byte) response {
			return call(t, http.MethodGet, uploadURL(server, modelID, links.ID), org.key, nil)
		}, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo.failed = false
			archive := newArchive()
			links := startUpload(t, server, org.key, modelID, tt.name, archive)
			wantStatus(t, put(t, server, links.URL, archive), http.StatusInternalServerError)

			wantStatus(t, tt.retry(t, links, archive), tt.status)

			if fetched := call(t, http.MethodGet, archiveURL(server, modelID, links.ID), org.key, nil); !bytes.Equal(fetched.body, archive) {
				t.Fatalf("fetched archive %q, want %q", fetched.body, archive)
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

func (r cancelBeforeProgressIsRead) Upload(ctx context.Context, versionID string) (model.Upload, error) {
	if r.storage.step == "before its progress is read" {
		if err := r.storage.cancel(ctx); err != nil {
			return model.Upload{}, err
		}
	}
	return r.Repository.Upload(ctx, versionID)
}

func TestChunkRacingACancelAnswersGoneAndLeavesNothingInTheBucket(t *testing.T) {
	storage := &cancelDuring{Storage: testConfig.Storage}
	cfg := testConfig
	cfg.Storage = storage
	cfg.Models = cancelBeforeProgressIsRead{Repository: testConfig.Models, storage: storage}
	server := newServerWith(t, cfg)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	whole := func(links pendingUpload, archive []byte) response { return put(t, server, links.URL, archive) }
	tests := []struct {
		step string
		send func(links pendingUpload, archive []byte) response
	}{
		{"before its progress is read", whole},
		{"before its part is stored", whole},
		{"after its part is stored", func(links pendingUpload, archive []byte) response {
			return chunk(t, server, links.URL, 0, len(archive), archive[:5*mib])
		}},
		{"after its file is completed", whole},
	}
	for _, tt := range tests {
		t.Run(tt.step, func(t *testing.T) {
			v := bigArchive(t, 6*mib)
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
	stored := upload(t, server, org.key, modelID, "v1", newArchive())

	res := call(t, http.MethodDelete, uploadURL(server, modelID, stored.ID), org.key, nil)

	wantStatus(t, res, http.StatusConflict)
	if versions := listVersions(t, server, org.key, modelID); !reflect.DeepEqual(versions, []model.Version{stored}) {
		t.Fatalf("versions = %+v, want %+v still listed", versions, stored)
	}
}
