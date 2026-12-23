package api

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
)

const chunkWait = 5 * time.Second

type chunkWatch struct {
	model.Repository
	claimed, released chan string
}

func (r chunkWatch) ClaimChunk(ctx context.Context, f model.FileRef, until, now time.Time) (model.Upload, error) {
	u, err := r.Repository.ClaimChunk(ctx, f, until, now)
	if err == nil {
		r.claimed <- f.BuildID
	}
	return u, err
}

func (r chunkWatch) ReleaseChunk(ctx context.Context, f model.FileRef, until time.Time) error {
	err := r.Repository.ReleaseChunk(ctx, f, until)
	r.released <- f.BuildID
	return err
}

func watchedServer(t *testing.T, cfg Config) (*httptest.Server, chunkWatch) {
	t.Helper()
	return cuttingServer(t, cfg, model.ChunkDeadline)
}

func cuttingServer(t *testing.T, cfg Config, chunkDeadline func(time.Time, int64) time.Time) (*httptest.Server, chunkWatch) {
	t.Helper()
	watch := chunkWatch{Repository: cfg.Models, claimed: make(chan string, 64), released: make(chan string, 64)}
	cfg.Models = watch
	limits, err := newLimits(cfg)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(newHandler(cfg, testMaxFileSize, testSigner, testSigner.Verifier(cfg.ActiveServiceAccounts), idleTimeout, chunkDeadline, limits, nil, false))
	t.Cleanup(server.Close)
	return server, watch
}

func waitFor(t *testing.T, events chan string, what string, n int) {
	t.Helper()
	for i := range n {
		select {
		case <-events:
		case <-time.After(chunkWait):
			t.Fatalf("%d of %d chunks %s, want all", i, n, what)
		}
	}
}

type heldChunk struct {
	conn net.Conn
	rest []byte
}

func holdChunk(t *testing.T, server *httptest.Server, link string, start, total int, body []byte) heldChunk {
	t.Helper()
	host := strings.TrimPrefix(server.URL, "http://")
	conn, err := net.Dial("tcp", host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	sent := len(body) / 2
	if _, err := fmt.Fprintf(conn, "PUT %s HTTP/1.1\r\nHost: %s\r\nContent-Range: bytes %d-%d/%d\r\nContent-Length: %d\r\n\r\n%s", link, host, start, start+len(body)-1, total, len(body), body[:sent]); err != nil {
		t.Fatal(err)
	}
	return heldChunk{conn, body[sent:]}
}

func (h heldChunk) answer(t *testing.T) response {
	t.Helper()
	if err := h.conn.SetReadDeadline(time.Now().Add(chunkWait)); err != nil {
		t.Fatal(err)
	}
	res, err := http.ReadResponse(bufio.NewReader(h.conn), nil)
	if err != nil {
		t.Fatalf("no answer to the held chunk: %v", err)
	}
	return readResponse(t, res)
}

func (h heldChunk) cut(t *testing.T) response {
	t.Helper()
	if err := h.conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	return h.answer(t)
}

func (h heldChunk) finish(t *testing.T) response {
	t.Helper()
	if _, err := h.conn.Write(h.rest); err != nil {
		t.Fatal(err)
	}
	return h.answer(t)
}

func holdChunks(t *testing.T, server *httptest.Server, watch chunkWatch, org tenant, n int) []heldChunk {
	t.Helper()
	tg := newTarget(t, server, org)
	held := make([]heldChunk, n)
	for i := range held {
		archive := newArchive()
		held[i] = holdChunk(t, server, tg.start(t, org.key, archive).URL, 0, len(archive), archive)
	}
	waitFor(t, watch.claimed, "claimed their build", n)
	return held
}

func TestSlowChunksOfOneOrganizationNeverStopAnotherOrganizationsUpload(t *testing.T) {
	server, watch := watchedServer(t, testConfig)
	slow, other := newTenant(t), newTenant(t)
	holdChunks(t, server, watch, slow, 8)

	res := put(t, server, newTarget(t, server, other).start(t, other.key, []byte("model")).URL, []byte("model"))

	wantStatus(t, res, http.StatusCreated)
}

func TestMoreThanEightChunksAtOnceForDifferentBuildsAreAllAccepted(t *testing.T) {
	server, watch := watchedServer(t, testConfig)
	held := holdChunks(t, server, watch, newTenant(t), 9)

	for i, h := range held {
		if res := h.finish(t); res.status != http.StatusCreated {
			t.Fatalf("chunk %d = %d %s, want 201", i, res.status, res.body)
		}
	}
}

func TestAChunkSlowerThanTheMinimalRateIsCutWhateverLengthItDeclaresAndTheUploadResumes(t *testing.T) {
	server := newServer(t)
	cutting, watch := cuttingServer(t, testConfig, func(start time.Time, length int64) time.Time {
		if length < mib {
			return start.Add(200 * time.Millisecond)
		}
		return start.Add(time.Hour)
	})
	org := newTenant(t)
	tg := newTarget(t, server, org)
	archive := bigArchive(t, 6*mib)
	links := tg.start(t, org.key, archive)
	wantStatus(t, chunk(t, server, links.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)
	slow := holdChunk(t, cutting, links.URL, 5*mib, len(archive), archive[5*mib:])
	waitFor(t, watch.claimed, "claimed their build", 1)

	cut := slow.answer(t)

	wantStatus(t, cut, http.StatusBadRequest)
	got := decode[uploadStatus](t, call(t, http.MethodGet, tg.uploadURL(links.ID), org.key, nil))
	if got.Received != 5*mib {
		t.Fatalf("received after the cut = %d, want %d", got.Received, 5*mib)
	}
	wantStatus(t, chunk(t, server, got.URL, 5*mib, len(archive), archive[5*mib:]), http.StatusCreated)
	if fetched := storedFile(t, org, tg, links.ID); !bytes.Equal(fetched, archive) {
		t.Fatalf("stored %d bytes, want the %d sent byte for byte", len(fetched), len(archive))
	}
}

type slowAssembly struct {
	model.Storage
	assembling chan struct{}
	done       chan struct{}
}

func (s slowAssembly) CompleteUpload(ctx context.Context, key, uploadID string, etags []string) error {
	select {
	case s.assembling <- struct{}{}:
		<-s.done
	default:
	}
	return s.Storage.CompleteUpload(ctx, key, uploadID, etags)
}

func TestALastChunkIsHeldUntilItsFileIsAssembledEvenPastItsChunkDeadline(t *testing.T) {
	cfg := testConfig
	storage := slowAssembly{testBucket, make(chan struct{}, 1), make(chan struct{})}
	cfg.Storage = everywhere(storage)
	server, watch := cuttingServer(t, cfg, func(start time.Time, _ int64) time.Time {
		return start.Add(200 * time.Millisecond)
	})
	org := newTenant(t)
	archive := newArchive()
	links := newTarget(t, server, org).start(t, org.key, archive)
	first := holdChunk(t, server, links.URL, 0, len(archive), archive)
	waitFor(t, watch.claimed, "claimed their build", 1)
	if _, err := first.conn.Write(first.rest); err != nil {
		t.Fatal(err)
	}
	<-storage.assembling
	time.Sleep(300 * time.Millisecond)

	resent := put(t, server, links.URL, archive)

	wantStatus(t, resent, http.StatusConflict)
	close(storage.done)
	wantStatus(t, first.answer(t), http.StatusCreated)
}

func TestASecondChunkOfABuildInFlightIsRefusedUntilTheFirstCompletes(t *testing.T) {
	server, watch := watchedServer(t, testConfig)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	tests := []struct {
		name   string
		second func(first []byte) []byte
	}{
		{"same bytes", func(first []byte) []byte { return first }},
		{"different bytes", func(first []byte) []byte { return bytes.ToUpper(first) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive := bytes.ToLower(newArchive())
			links := tg.start(t, org.key, archive)
			first := holdChunk(t, server, links.URL, 0, len(archive), archive)
			waitFor(t, watch.claimed, "claimed their build", 1)

			res := put(t, server, links.URL, tt.second(archive))

			wantStatus(t, res, http.StatusConflict)
			if got, want := string(res.body)+res.header.Get("Retry-After"), `{"error":"another chunk of this build is in progress"}`+"\n10"; got != want {
				t.Fatalf("answer and Retry-After = %q, want %q", got, want)
			}
			wantStatus(t, first.finish(t), http.StatusCreated)
			if fetched := storedFile(t, org, tg, links.ID); !bytes.Equal(fetched, archive) {
				t.Fatalf("stored %q, want the first chunk's %q", fetched, archive)
			}
		})
	}
}

func TestAChunkResentAfterItsConnectionDroppedIsAcceptedOnceTheAPISawTheDrop(t *testing.T) {
	server, watch := watchedServer(t, testConfig)
	org := newTenant(t)
	archive := newArchive()
	links := newTarget(t, server, org).start(t, org.key, archive)
	dropped := holdChunk(t, server, links.URL, 0, len(archive), archive)
	waitFor(t, watch.claimed, "claimed their build", 1)
	if err := dropped.conn.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, watch.released, "released their build", 1)

	res := put(t, server, links.URL, archive)

	wantStatus(t, res, http.StatusCreated)
}
