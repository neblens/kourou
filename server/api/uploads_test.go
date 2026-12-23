package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/driver/storage/fs"
)

func cancelOf(org tenant, tg target, buildID string) func(context.Context) error {
	return func(ctx context.Context) error {
		return model.Cancel(ctx, testConfig.Models, org.id, model.FileRef{ModelID: tg.modelID, VersionID: tg.versionID, BuildID: buildID})
	}
}

func TestCutChunkIsResumedFromTheReceivedBytesThroughFreshLinks(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	archive := bigArchive(t, 13*mib)
	total := len(archive)
	links := tg.start(t, org.key, archive)
	first := chunk(t, server, links.URL, 0, total, archive[:5*mib])
	wantStatus(t, first, http.StatusNoContent)
	if got, want := first.header.Get("Range"), fmt.Sprintf("bytes=0-%d", 5*mib-1); got != want {
		t.Fatalf("Range = %q, want %q", got, want)
	}

	cut := holdChunk(t, server, links.URL, 5*mib, total, archive[5*mib:11*mib]).cut(t)

	if got, want := string(cut.body), `{"error":"invalid upload: body cut off or unreadable"}`+"\n"; cut.status != http.StatusBadRequest || got != want {
		t.Fatalf("cut chunk = %d %q, want %d %q", cut.status, got, http.StatusBadRequest, want)
	}
	res := call(t, http.MethodGet, tg.uploadURL(links.ID), org.key, nil)
	wantStatus(t, res, http.StatusOK)
	got := decode[uploadStatus](t, res)
	want := uploadStatus{ID: links.ID, State: "uploading", UploadExpiresAt: got.UploadExpiresAt, Size: int64(total), Received: 5 * mib, URL: got.URL, ExpiresAt: got.ExpiresAt}
	if got != want || !got.UploadExpiresAt.Equal(links.UploadExpiresAt) || !got.ExpiresAt.After(time.Now()) || got.URL == "" {
		t.Fatalf("status = %+v, want %+v expiring at %v, with a fresh link", got, want, links.UploadExpiresAt)
	}
	resumed := int(got.Received)
	wantStatus(t, chunk(t, server, got.URL, resumed, total, archive[resumed:11*mib]), http.StatusNoContent)
	wantStatus(t, chunk(t, server, got.URL, 11*mib, total, archive[11*mib:]), http.StatusCreated)
	if fetched := storedFile(t, org, tg, links.ID); !bytes.Equal(fetched, archive) {
		t.Fatalf("stored %d bytes, want the %d sent byte for byte", len(fetched), total)
	}
}

func TestMalformedChunksAreRefusedAndChangeNothing(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	archive := bigArchive(t, 13*mib)
	links := tg.start(t, org.key, archive)
	head := archive[:16]
	lengthMismatch := chunkRequest(t, server, links.URL, 0, len(archive), head[:len(head)-1])
	lengthMismatch.Header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(head)-1, len(archive)))
	noRange := chunkRequest(t, server, links.URL, 0, len(archive), head)
	noRange.Header.Del("Content-Range")
	trailing := chunkRequest(t, server, links.URL, 0, len(archive), head)
	trailing.Header.Set("Content-Range", trailing.Header.Get("Content-Range")+", extra")
	signed := chunkRequest(t, server, links.URL, 0, len(archive), head)
	signed.Header.Set("Content-Range", fmt.Sprintf("bytes +0-%d/%d", len(head)-1, len(archive)))
	const chunkSizeRefusal = "invalid upload: a chunk must be at most 4294967296 bytes, and at least 5242880 and a multiple of 65536 unless it ends the file"
	tests := []struct {
		name   string
		req    *http.Request
		reason string
	}{
		{"non-final chunk under 5 MiB", chunkRequest(t, server, links.URL, 0, len(archive), archive[:5*mib-1]), chunkSizeRefusal},
		{"non-final chunk not a multiple of 64 KiB", chunkRequest(t, server, links.URL, 0, len(archive), archive[:5*mib+1]), chunkSizeRefusal},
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
	got := decode[uploadStatus](t, call(t, http.MethodGet, tg.uploadURL(links.ID), org.key, nil))
	if got.Received != 0 {
		t.Fatalf("received = %d, want 0", got.Received)
	}
}

func TestChunkAtAnotherOffsetThanTheReceivedBytesIsRefusedNamingTheNextByte(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	archive := bigArchive(t, 6*mib)
	links := newTarget(t, server, org).start(t, org.key, archive)
	wantStatus(t, chunk(t, server, links.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)

	res := chunk(t, server, links.URL, 0, len(archive), archive[:mib])

	wantStatus(t, res, http.StatusConflict)
	if reason, want := decode[struct{ Error string }](t, res).Error, "wrong offset: next expected byte is 5242880"; reason != want {
		t.Fatalf("reason = %q, want %q", reason, want)
	}
	if retryAfter := res.header.Get("Retry-After"); retryAfter != "" {
		t.Fatalf("Retry-After = %q, want none, since only a busy build asks to wait", retryAfter)
	}
}

func TestFileWithAWrongChecksumRestartsFromByteZero(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	archive := bigArchive(t, 5*mib+1024)
	links := tg.start(t, org.key, archive)
	wantStatus(t, chunk(t, server, links.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)

	res := chunk(t, server, links.URL, 5*mib, len(archive), bytes.Repeat([]byte("x"), 1024))

	wantStatus(t, res, http.StatusUnprocessableEntity)
	if reason := decode[struct{ Error string }](t, res).Error; !strings.Contains(reason, "damaged") {
		t.Fatalf("reason = %q, want it to name the file as damaged", reason)
	}
	if got := decode[uploadStatus](t, call(t, http.MethodGet, tg.uploadURL(links.ID), org.key, nil)); got.Received != 0 {
		t.Fatalf("received = %d, want 0", got.Received)
	}
	if objects := objectsUnder(t, tg.prefix); len(objects) != 0 {
		t.Fatalf("objects left = %v, want none", objects)
	}
	wantStatus(t, put(t, server, links.URL, archive), http.StatusCreated)
}

func TestCanceledUploadRefusesChunksAndLeavesNothingInTheBucket(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	archive := bigArchive(t, 6*mib)
	links := tg.start(t, org.key, archive)
	wantStatus(t, chunk(t, server, links.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)

	wantStatus(t, call(t, http.MethodDelete, tg.uploadURL(links.ID), org.key, nil), http.StatusNoContent)

	wantCanceled(t, chunk(t, server, links.URL, 5*mib, len(archive), archive[5*mib:]))
	wantCanceled(t, call(t, http.MethodGet, tg.uploadURL(links.ID), org.key, nil))
	drain(t)
	wantEmptyBucket(t, tg.prefix)
}

func TestUploadStaysResumableForItsLifetime(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tests := []struct {
		name     string
		lifetime any
		want     time.Duration
	}{
		{"default", nil, 24 * time.Hour},
		{"chosen", 3600, time.Hour},
	}
	tg := newTarget(t, server, org)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := tg.request(newArchive())
			if tt.lifetime != nil {
				body["upload_lifetime"] = tt.lifetime
			}
			before := time.Now()

			res := call(t, http.MethodPost, tg.collection, org.key, body)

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
	org := newTenant(t)
	expiring, keeping := newTarget(t, server, org), newTarget(t, server, org)
	archive := bigArchive(t, 6*mib)
	hourLong := expiring.request(archive)
	hourLong["upload_lifetime"] = 3600
	res := call(t, http.MethodPost, expiring.collection, org.key, hourLong)
	wantStatus(t, res, http.StatusCreated)
	expired, kept := decode[pendingUpload](t, res), keeping.start(t, org.key, archive)
	wantStatus(t, chunk(t, server, expired.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)

	if err := testConfig.Models.CancelExpired(context.Background(), time.Now().Add(2*time.Hour)); err != nil {
		t.Fatalf("CancelExpired = %v", err)
	}
	drain(t)

	wantStatus(t, call(t, http.MethodGet, expiring.uploadURL(expired.ID), org.key, nil), http.StatusGone)
	wantEmptyBucket(t, expiring.prefix)
	if got := decode[uploadStatus](t, call(t, http.MethodGet, keeping.uploadURL(kept.ID), org.key, nil)); got.State != "uploading" {
		t.Fatalf("kept state = %q, want uploading", got.State)
	}
	if unfinished := unfinishedUploadsUnder(t, keeping.prefix); len(unfinished) != 1 {
		t.Fatalf("kept unfinished uploads = %v, want its file's", unfinished)
	}
}

func TestDeclaredSizeOverTheOrganizationCapIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	body := tg.request(newArchive())
	body["size"] = testMaxFileSize + 1

	res := call(t, http.MethodPost, tg.collection, org.key, body)

	wantStatus(t, res, http.StatusRequestEntityTooLarge)
	if reason, want := decode[struct{ Error string }](t, res).Error, "file too large: larger than 33554432 bytes"; reason != want {
		t.Fatalf("reason = %q, want %q", reason, want)
	}
}

type failStoreOnce struct {
	model.Repository
	failed bool
}

func (r *failStoreOnce) StoreBuild(ctx context.Context, f model.FileRef, size int64, object string) (model.Build, error) {
	if !r.failed {
		r.failed = true
		return model.Build{}, errors.New("database unreachable")
	}
	return r.Repository.StoreBuild(ctx, f, size, object)
}

func TestFileWhoseStoringFailedIsStoredWithoutResendingIt(t *testing.T) {
	repo := &failStoreOnce{Repository: testConfig.Models}
	cfg := testConfig
	cfg.Models = repo
	server := newServerWith(t, cfg)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	tests := []struct {
		name   string
		retry  func(t *testing.T, links pendingUpload, archive []byte) response
		status int
	}{
		{"by sending the last chunk again", func(t *testing.T, links pendingUpload, archive []byte) response {
			return put(t, server, links.URL, archive)
		}, http.StatusCreated},
		{"by asking the upload status", func(t *testing.T, links pendingUpload, _ []byte) response {
			return call(t, http.MethodGet, tg.uploadURL(links.ID), org.key, nil)
		}, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo.failed = false
			archive := newArchive()
			links := tg.start(t, org.key, archive)
			wantStatus(t, put(t, server, links.URL, archive), http.StatusInternalServerError)

			wantStatus(t, tt.retry(t, links, archive), tt.status)

			if fetched := storedFile(t, org, tg, links.ID); !bytes.Equal(fetched, archive) {
				t.Fatalf("stored file %q, want %q", fetched, archive)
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

func (r cancelBeforeProgressIsRead) ClaimChunk(ctx context.Context, f model.FileRef, until, now time.Time) (model.Upload, error) {
	if r.storage.step == "before its progress is read" {
		if err := r.storage.cancel(ctx); err != nil {
			return model.Upload{}, err
		}
	}
	return r.Repository.ClaimChunk(ctx, f, until, now)
}

func TestChunkRacingACancelAnswersGoneAndLeavesNothingInTheBucket(t *testing.T) {
	storage := &cancelDuring{Storage: testBucket}
	cfg := testConfig
	cfg.Storage = everywhere(storage)
	cfg.Models = cancelBeforeProgressIsRead{Repository: testConfig.Models, storage: storage}
	server := newServerWith(t, cfg)
	org := newTenant(t)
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
			tg := newTarget(t, server, org)
			links := tg.start(t, org.key, v)
			storage.step = tt.step
			storage.cancel = cancelOf(org, tg, links.ID)

			res := tt.send(links, v)
			drain(t)

			wantCanceled(t, res)
			wantEmptyBucket(t, tg.prefix)
		})
	}
}

type staleStatus struct {
	model.Repository
}

func (r staleStatus) UploadStatus(ctx context.Context, organizationID string, f model.FileRef) (model.UploadStatus, error) {
	s, err := r.Repository.UploadStatus(ctx, organizationID, f)
	s.State = model.StateUploading
	return s, err
}

func TestCancelThatRacesTheLastChunkOfAStoredBuildIsRefused(t *testing.T) {
	cfg := testConfig
	cfg.Models = staleStatus{testConfig.Models}
	server := newServerWith(t, cfg)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	stored := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))

	res := call(t, http.MethodDelete, tg.uploadURL(stored.ID), org.key, nil)

	wantStatus(t, res, http.StatusConflict)
	if found := decode[model.VersionDetail](t, call(t, http.MethodGet, versionURL(server, tg.modelID, tg.versionID), org.key, nil)); !reflect.DeepEqual(found.Builds, []model.Build{stored}) {
		t.Fatalf("builds = %+v, want %+v still stored", found.Builds, stored)
	}
}

type purgeBeforePublish struct {
	model.Storage
	cancel    func(context.Context) error
	completed string
	assembled chan string
}

type lateAbort struct {
	model.Storage
}

func (lateAbort) AbortUpload(context.Context, string, string) error {
	return nil
}

func (s *purgeBeforePublish) CompleteUpload(ctx context.Context, key, uploadID string, etags []string) error {
	s.completed = key
	if err := s.cancel(ctx); err != nil {
		return err
	}
	if err := job.Drain(ctx, testConfig.Logs, testConfig.Jobs, time.Minute, map[string]job.Handler{model.KindPurgeFiles: model.PurgeFiles(everywhere(lateAbort{s.Storage}))}); err != nil {
		return err
	}
	if err := s.Storage.CompleteUpload(ctx, key, uploadID, etags); err != nil {
		return err
	}
	if s.assembled != nil {
		s.assembled <- key
		<-ctx.Done()
	}
	return nil
}

func TestUploadCanceledAsItsLastChunkCompletesLeavesNoObjectInStorage(t *testing.T) {
	dir, err := fs.Open(context.Background(), testConfig.Logs, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	noFile := func(t *testing.T, _ target, key string) {
		if body, err := dir.Get(context.Background(), key, 0); err == nil {
			_ = body.Close()
			t.Fatalf("object %q left in storage, want it deleted", key)
		}
	}
	noObject := func(t *testing.T, tg target, _ string) { wantEmptyBucket(t, tg.prefix) }
	tests := []struct {
		name       string
		storage    model.Storage
		clientGone bool
		wantGone   func(t *testing.T, tg target, key string)
	}{
		{"filesystem", dir, false, noFile},
		{"S3", testBucket, false, noObject},
		{"S3, once its client is gone", testBucket, true, noObject},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			storage := &purgeBeforePublish{Storage: tt.storage}
			cfg := testConfig
			cfg.Storage = everywhere(storage)
			server, watch := watchedServer(t, cfg)
			org := newTenant(t)
			tg := newTarget(t, server, org)
			archive := newArchive()
			links := tg.start(t, org.key, archive)
			storage.cancel = cancelOf(org, tg, links.ID)

			if tt.clientGone {
				storage.assembled = make(chan string, 1)
				sent := holdChunk(t, server, links.URL, 0, len(archive), archive)
				if _, err := sent.conn.Write(sent.rest); err != nil {
					t.Fatal(err)
				}
				waitFor(t, storage.assembled, "assembled", 1)
				if err := sent.conn.Close(); err != nil {
					t.Fatal(err)
				}
				waitFor(t, watch.released, "released their build", 1)
			} else {
				wantCanceled(t, put(t, server, links.URL, archive))
			}

			tt.wantGone(t, tg, storage.completed)
		})
	}
}
