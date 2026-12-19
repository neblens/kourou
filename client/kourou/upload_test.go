package kourou

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
)

const (
	mib       = 1 << 20
	buildsURL = "/v1/models/" + id + "/versions/" + id + "/builds"
)

func init() { retryDelay = time.Millisecond }

type putAnswer func(f *fakeAPI, w http.ResponseWriter, r *http.Request)

type fakeAPI struct {
	t            *testing.T
	mu           sync.Mutex
	firstExpires time.Duration
	script       []putAnswer
	size         int64
	sha256       string
	discard      bool
	slowStates   int
	received     int64
	stored       []byte
	puts         []string
}

func newFakeAPI(t *testing.T, script ...putAnswer) (*fakeAPI, *Client) {
	t.Helper()
	f := &fakeAPI{t: t, firstExpires: time.Hour, script: script}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	return f, newTestClient(t, server.URL)
}

func (f *fakeAPI) link(signature string, lifetime time.Duration) map[string]any {
	return map[string]any{"url": buildsURL + "/" + id + "/file?signature=" + signature, "expires_at": time.Now().Add(lifetime)}
}

func (f *fakeAPI) build() model.Build {
	return model.Build{ID: id, Runtime: "onnxruntime", Quantization: "int8", Size: f.size, SHA256: f.sha256}
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.Method + " " + r.URL.Path {
	case "POST " + buildsURL:
		var req struct {
			Size   int64  `json:"size"`
			SHA256 string `json:"sha256"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			f.t.Error(err)
		}
		f.size, f.sha256 = req.Size, req.SHA256
		started := f.link("first", f.firstExpires)
		started["id"] = id
		answer(w, http.StatusCreated, started)
	case "GET " + buildsURL + "/" + id + "/upload":
		if f.slowStates > 0 {
			f.slowStates--
			select {
			case <-r.Context().Done():
				return
			case <-time.After(time.Second):
				f.t.Error("state refresh still waited for after a second, want it abandoned at the delay")
			}
		}
		state := model.StateUploading
		if f.received == f.size {
			state = model.StateStored
		}
		status := f.link("fresh", time.Hour)
		status["id"], status["state"], status["size"], status["received"] = id, state, f.size, f.received
		answer(w, http.StatusOK, status)
	case "GET /v1/models/" + id + "/versions/" + id:
		answer(w, http.StatusOK, model.VersionDetail{Version: model.Version{ID: id}, Builds: []model.Build{f.build()}})
	case "PUT " + buildsURL + "/" + id + "/file":
		n := len(f.puts)
		f.puts = append(f.puts, r.Header.Get("Content-Range")+" "+r.URL.RawQuery+" key="+r.Header.Get("Authorization"))
		if n < len(f.script) && f.script[n] != nil {
			f.script[n](f, w, r)
			return
		}
		accept(f, w, r)
	default:
		f.t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
	}
}

func answer(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func store(f *fakeAPI, r *http.Request) {
	var kept bytes.Buffer
	body := io.Writer(&kept)
	if f.discard {
		body = io.Discard
	}
	n, err := io.Copy(body, r.Body)
	if err != nil {
		f.t.Error(err)
	}
	f.stored = append(f.stored, kept.Bytes()...)
	f.received += n
}

func accept(f *fakeAPI, w http.ResponseWriter, r *http.Request) {
	store(f, r)
	switch {
	case f.received < f.size:
		w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", f.received-1))
		w.WriteHeader(http.StatusNoContent)
	case !f.discard && checksum(f.stored) != f.sha256:
		f.stored, f.received = nil, 0
		answer(w, http.StatusUnprocessableEntity, map[string]string{"error": "checksum mismatch"})
	default:
		answer(w, http.StatusCreated, f.build())
	}
}

func hangUp(w http.ResponseWriter) {
	conn, _, err := w.(http.Hijacker).Hijack()
	if err == nil {
		err = conn.Close()
	}
	if err != nil {
		panic(err)
	}
}

func drop(_ *fakeAPI, w http.ResponseWriter, _ *http.Request) { hangUp(w) }

func storeThenDrop(f *fakeAPI, w http.ResponseWriter, r *http.Request) {
	store(f, r)
	hangUp(w)
}

type zeros struct{}

func (zeros) ReadAt(p []byte, _ int64) (int, error) {
	clear(p)
	return len(p), nil
}

func refuse(status int, retryAfter string) putAnswer {
	return func(_ *fakeAPI, w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", retryAfter)
		answer(w, status, map[string]string{"error": "refused"})
	}
}

func randomFile(t *testing.T, size int) []byte {
	t.Helper()
	b := make([]byte, size)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func checksum(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

var int8Build = NewBuild{Runtime: "onnxruntime", Quantization: "int8"}

func uploadFile(t *testing.T, c *Client, file []byte) (model.Build, error) {
	t.Helper()
	return c.UploadBuild(t.Context(), id, id, int8Build, bytes.NewReader(file), int64(len(file)))
}

func wantStored(t *testing.T, f *fakeAPI, file []byte, got model.Build, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if want := f.build(); got != want || !bytes.Equal(f.stored, file) {
		t.Fatalf("build = %+v with %d bytes stored, want %+v with the %d sent byte for byte", got, len(f.stored), want, len(file))
	}
}

func wantPuts(t *testing.T, f *fakeAPI, want ...string) {
	t.Helper()
	if !reflect.DeepEqual(f.puts, want) {
		t.Fatalf("chunks sent = %q, want %q", f.puts, want)
	}
}

func put(start, end, total int, signature string) string {
	return fmt.Sprintf("bytes %d-%d/%d signature=%s key=", start, end, total, signature)
}

func chunks(start, total int, lengths ...int) []string {
	puts := make([]string, len(lengths))
	for i, n := range lengths {
		puts[i] = put(start, start+n-1, total, "fresh")
		start += n
	}
	return puts
}

func TestFileIsSentFromTheExpectedByteInChunksOfTheChosenSizeThroughTheLinkWithoutTheKey(t *testing.T) {
	const gib = 1 << 30
	floor := int(model.ChunkFloor(400 * gib))
	cases := []struct {
		name      string
		chunkSize int64
		size      int
		received  int
		want      []string
	}{
		{"under the size, in one chunk", 0, 3, 0, chunks(0, 3, 3)},
		{"64 MiB by default, the last shorter", 0, 200 * mib, 0, chunks(0, 200*mib, 64*mib, 64*mib, 64*mib, 8*mib)},
		{"the chosen size, whatever the upload began with", 128 * mib, 200 * mib, 32 * mib, chunks(32*mib, 200*mib, 128*mib, 40*mib)},
		{"the API's floor over 32 MiB", 32 * mib, 400 * gib, 400*gib - floor - mib, chunks(400*gib-floor-mib, 400*gib, floor, mib)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, c := newFakeAPI(t)
			f.discard, f.size, f.received = true, int64(tc.size), int64(tc.received)
			if tc.chunkSize > 0 {
				c.chunkSize = tc.chunkSize
			}

			_, err := c.ResumeUpload(t.Context(), id, id, id, zeros{}, int64(tc.size))

			if err != nil {
				t.Fatal(err)
			}
			wantPuts(t, f, tc.want...)
		})
	}
}

func TestChunkWhoseConnectionDropsIsResentFromTheBytesReceived(t *testing.T) {
	f, c := newFakeAPI(t, nil, drop)
	c.chunkSize = 5 * mib
	file := randomFile(t, 11*mib)

	got, err := uploadFile(t, c, file)

	wantStored(t, f, file, got, err)
	wantPuts(t, f, put(0, 5*mib-1, 11*mib, "first"), put(5*mib, 10*mib-1, 11*mib, "first"), put(5*mib, 10*mib-1, 11*mib, "fresh"), put(10*mib, 11*mib-1, 11*mib, "fresh"))
}

func TestLastChunkStoredBeforeTheConnectionDropsAnswersTheStoredBuild(t *testing.T) {
	f, c := newFakeAPI(t, storeThenDrop)
	file := randomFile(t, 3)

	got, err := uploadFile(t, c, file)

	wantStored(t, f, file, got, err)
}

func TestChunkSlowerThanTheDelayIsStillStored(t *testing.T) {
	slow := func(f *fakeAPI, w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		accept(f, w, r)
	}
	shortenDefaultTimeout(t, 20*time.Millisecond)
	f, c := newFakeAPI(t, slow)
	file := randomFile(t, 3)

	got, err := uploadFile(t, c, file)

	wantStored(t, f, file, got, err)
}

func TestStateRefreshTimingOutMidUploadIsRetried(t *testing.T) {
	shortenDefaultTimeout(t, 50*time.Millisecond)
	f, c := newFakeAPI(t, drop)
	f.slowStates = 1
	file := randomFile(t, 3)

	got, err := uploadFile(t, c, file)

	wantStored(t, f, file, got, err)
}

func TestLinkAboutToExpireIsRefreshedBeforeSending(t *testing.T) {
	f, c := newFakeAPI(t)
	f.firstExpires = 4 * time.Minute
	file := randomFile(t, 3)

	got, err := uploadFile(t, c, file)

	wantStored(t, f, file, got, err)
	wantPuts(t, f, put(0, 2, 3, "fresh"))
}

func TestUploadFailingThreeTimesWithoutProgressHandsBackItsBuildToResume(t *testing.T) {
	f, c := newFakeAPI(t, nil, drop, refuse(http.StatusInternalServerError, ""), refuse(http.StatusConflict, ""))
	c.chunkSize = 5 * mib
	file := randomFile(t, 6*mib)

	_, err := uploadFile(t, c, file)

	var failed *UploadError
	if !errors.As(err, &failed) || failed.BuildID != id || len(f.puts) != 4 {
		t.Fatalf("err = %v after %d chunks, want an *UploadError for build %s after the first chunk and 3 failed attempts", err, len(f.puts), id)
	}
	got, err := c.ResumeUpload(t.Context(), id, id, id, bytes.NewReader(file), int64(len(file)))
	wantStored(t, f, file, got, err)
}

func TestUploadRefusedByTheAPIFailsAtOnce(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusNotFound, http.StatusGone, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f, c := newFakeAPI(t, refuse(status, ""))

			_, err := uploadFile(t, c, randomFile(t, 3))

			var refused *Error
			if !errors.As(err, &refused) || *refused != (Error{Status: status, Message: "refused"}) || len(f.puts) != 1 {
				t.Fatalf("err = %v after %d chunks, want status %d after one", err, len(f.puts), status)
			}
		})
	}
}

func TestBusyAPIIsWaitedForWithinTheContext(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		retryAfter string
	}{
		{"unavailable, in seconds", http.StatusServiceUnavailable, "30"},
		{"unavailable, as an HTTP date", http.StatusServiceUnavailable, time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat)},
		{"another chunk in progress", http.StatusConflict, "30"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, c := newFakeAPI(t, refuse(tc.status, tc.retryAfter))
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			file := randomFile(t, 3)

			_, err := c.UploadBuild(ctx, id, id, int8Build, bytes.NewReader(file), int64(len(file)))

			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err = %v, want the context deadline while waiting Retry-After", err)
			}
		})
	}
}

func TestUploadAskedToWaitOverAMinuteHandsBackItsBuildAtOnce(t *testing.T) {
	for _, status := range []int{http.StatusConflict, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			f, c := newFakeAPI(t, refuse(status, "3600"))

			_, err := uploadFile(t, c, randomFile(t, 3))

			var failed *UploadError
			var refused *Error
			if !errors.As(err, &failed) || failed.BuildID != id || !errors.As(err, &refused) || refused.RetryAfter != time.Hour || len(f.puts) != 1 {
				t.Fatalf("err = %v after %d chunks, want an *UploadError for build %s carrying the hour-long Retry-After after one chunk", err, len(f.puts), id)
			}
		})
	}
}

func TestChunkRefusedWhileAnotherIsInProgressIsResentWithoutSpendingAnAttempt(t *testing.T) {
	f, c := newFakeAPI(t, drop, refuse(http.StatusConflict, "1"), drop)
	file := randomFile(t, 3)

	got, err := uploadFile(t, c, file)

	wantStored(t, f, file, got, err)
	wantPuts(t, f, put(0, 2, 3, "first"), put(0, 2, 3, "fresh"), put(0, 2, 3, "fresh"), put(0, 2, 3, "fresh"))
}

func TestRateLimitedChunkIsResentAfterRetryAfter(t *testing.T) {
	f, c := newFakeAPI(t, refuse(http.StatusTooManyRequests, "0"))
	file := randomFile(t, 3)

	got, err := uploadFile(t, c, file)

	wantStored(t, f, file, got, err)
	wantPuts(t, f, put(0, 2, 3, "first"), put(0, 2, 3, "first"))
}

func TestFailedAttemptsAreRetriedAfterAGrowingDelay(t *testing.T) {
	retryDelay = 50 * time.Millisecond
	t.Cleanup(func() { retryDelay = time.Millisecond })
	f, c := newFakeAPI(t, refuse(http.StatusInternalServerError, ""), refuse(http.StatusInternalServerError, ""))
	file := randomFile(t, 3)
	start := time.Now()

	got, err := uploadFile(t, c, file)

	wantStored(t, f, file, got, err)
	if elapsed := time.Since(start); elapsed < 3*retryDelay {
		t.Fatalf("stored after %v, want at least %v of delay between the 3 attempts", elapsed, 3*retryDelay)
	}
}

func TestUntrustedCertificateFailsAtOnce(t *testing.T) {
	var connections atomic.Int32
	server := httptest.NewUnstartedServer(http.NotFoundHandler())
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.StartTLS()
	t.Cleanup(server.Close)
	file := randomFile(t, 3)

	_, err := newTestClient(t, server.URL).ResumeUpload(t.Context(), id, id, id, bytes.NewReader(file), int64(len(file)))

	if err == nil || connections.Load() != 1 {
		t.Fatalf("err = %v after %d connections, want an error after one", err, connections.Load())
	}
}

func TestChunkAnsweredWithoutTheBytesReceivedFailsAtOnce(t *testing.T) {
	f, c := newFakeAPI(t, func(_ *fakeAPI, w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })

	_, err := uploadFile(t, c, randomFile(t, 6*mib))

	var failed *UploadError
	if !errors.As(err, &failed) || failed.BuildID != id || len(f.puts) != 1 {
		t.Fatalf("err = %v after %d chunks, want an *UploadError for build %s after one", err, len(f.puts), id)
	}
}

func TestFileShorterThanItsSizeIsRefusedBeforeStartingABuild(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { t.Errorf("unexpected %s %s", r.Method, r.URL.Path) }))
	t.Cleanup(server.Close)

	_, err := newTestClient(t, server.URL).UploadBuild(t.Context(), id, id, int8Build, bytes.NewReader(randomFile(t, 3)), 4)

	if err == nil {
		t.Fatal("started a build for a file shorter than its size, want it refused")
	}
}

func TestBuildStillUploadingHandsBackItsIDToResumeOrCancel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusConflict, map[string]string{"error": "exists", "build_id": "unfinished"})
	}))
	t.Cleanup(server.Close)

	_, err := uploadFile(t, newTestClient(t, server.URL), randomFile(t, 3))

	var failed *UploadError
	if !errors.As(err, &failed) || failed.BuildID != "unfinished" {
		t.Fatalf("err = %v, want an *UploadError for the unfinished build", err)
	}
}
