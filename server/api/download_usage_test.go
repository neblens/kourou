package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organisation"
)

func serverCounting(t *testing.T, downloads *downloadTally, idle time.Duration) *httptest.Server {
	t.Helper()
	limits, err := newLimits(testConfig)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(newHandler(testConfig, testMaxFileSize, idle, limits, downloads))
	t.Cleanup(server.Close)
	return server
}

func downloadedBytes(t *testing.T, downloads *downloadTally, orgID string, month time.Time) int64 {
	t.Helper()
	ctx := context.Background()
	if err := downloads.flush(ctx, testConfig.Models); err != nil {
		t.Fatal(err)
	}
	_, n, err := testConfig.Models.DownloadUsage(ctx, orgID, month)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func thisMonth() time.Time {
	return organisation.MonthOf(time.Now())
}

func byLink(t *testing.T, server *httptest.Server, tg target, org tenant, buildID string) *http.Request {
	t.Helper()
	return request(t, http.MethodGet, server.URL+downloadLink(t, tg, org.key, buildID).URL, "", nil)
}

func byKey(t *testing.T, _ *httptest.Server, tg target, org tenant, buildID string) *http.Request {
	t.Helper()
	return request(t, http.MethodGet, tg.fileURL(buildID), org.key, nil)
}

var downloadPaths = []struct {
	name    string
	request func(t *testing.T, server *httptest.Server, tg target, org tenant, buildID string) *http.Request
}{
	{"signed link", byLink},
	{"key", byKey},
}

func wantDownloadLimitRefusal(t *testing.T, res response, limit, downloaded int64) {
	t.Helper()
	wantRefusal(t, res, http.StatusTooManyRequests, fmt.Sprintf("monthly download limit reached: limit of %d bytes, %d downloaded", limit, downloaded))
	now := time.Now()
	want := organisation.MonthOf(now).AddDate(0, 1, 0).Sub(now).Seconds()
	if got, err := strconv.ParseFloat(res.header.Get("Retry-After"), 64); err != nil || got < want-1 || got > want+1 {
		t.Fatalf("Retry-After = %q, want the %.0f seconds until next UTC month", res.header.Get("Retry-After"), want)
	}
}

func TestAFullDownloadAddsTheBuildSizeToTheCurrentMonth(t *testing.T) {
	for _, path := range downloadPaths {
		t.Run(path.name, func(t *testing.T) {
			server, org := newServer(t), newTenant(t)
			archive := newArchive()
			tg, b := storedBuild(t, server, org, archive)

			res := send(t, path.request(t, server, tg, org, b.ID))

			wantStatus(t, res, http.StatusOK)
			if got := downloadedBytes(t, testAPI.downloads, org.id, thisMonth()); got != sizeOf(archive) {
				t.Fatalf("downloaded bytes = %d, want %d", got, sizeOf(archive))
			}
		})
	}
}

func TestARangedDownloadAddsTheBytesOfItsRange(t *testing.T) {
	for _, path := range downloadPaths {
		t.Run(path.name, func(t *testing.T) {
			server, org := newServer(t), newTenant(t)
			tg, b := storedBuild(t, server, org, newArchive())
			req := path.request(t, server, tg, org, b.ID)
			req.Header.Set("Range", "bytes=2-5")

			res := send(t, req)

			wantStatus(t, res, http.StatusPartialContent)
			if got := downloadedBytes(t, testAPI.downloads, org.id, thisMonth()); got != 4 {
				t.Fatalf("downloaded bytes = %d, want 4", got)
			}
		})
	}
}

func TestADownloadCutShortAddsOnlyTheBytesWrittenBeforeTheCut(t *testing.T) {
	downloads := newDownloadTally(time.Now)
	server, org := serverCounting(t, downloads, idleTimeout), newTenant(t)
	archive := bigArchive(t, 16*mib)
	tg, b := storedBuild(t, server, org, archive)
	res, err := http.DefaultClient.Do(byLink(t, server, tg, org, b.ID))
	if err != nil {
		t.Fatal(err)
	}
	received := len(archive) / 4
	_, err = io.ReadFull(res.Body, make([]byte, received))
	_ = res.Body.Close()
	if err != nil {
		t.Fatal(err)
	}

	server.Close()

	if got := downloadedBytes(t, downloads, org.id, thisMonth()); got < int64(received) || got >= sizeOf(archive) {
		t.Fatalf("downloaded bytes = %d, want at least the %d received and under the %d of the build", got, received, len(archive))
	}
}

func TestARefusedRangeOrAHeadAddsNothing(t *testing.T) {
	tests := []struct {
		name    string
		method  string
		rangeOf func(archive []byte) string
		status  int
	}{
		{"range out of the file", http.MethodGet, func(a []byte) string { return fmt.Sprintf("bytes=%d-", len(a)) }, http.StatusRequestedRangeNotSatisfiable},
		{"HEAD", http.MethodHead, func([]byte) string { return "" }, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, org := newServer(t), newTenant(t)
			archive := newArchive()
			tg, b := storedBuild(t, server, org, archive)
			req := request(t, tt.method, server.URL+downloadLink(t, tg, org.key, b.ID).URL, "", nil)
			if r := tt.rangeOf(archive); r != "" {
				req.Header.Set("Range", r)
			}

			res := send(t, req)

			wantStatus(t, res, tt.status)
			if got := downloadedBytes(t, testAPI.downloads, org.id, thisMonth()); got != 0 {
				t.Fatalf("downloaded bytes = %d, want 0", got)
			}
		})
	}
}

func TestANewDownloadAtTheMonthlyLimitIsRefusedByLinkAndByKey(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	tg, b := storedBuild(t, server, org, archive)
	patchOrganisation(t, org, organisation.Patch{DownloadLimit: new(sizeOf(archive))})
	wantStatus(t, send(t, byKey(t, server, tg, org, b.ID)), http.StatusOK)
	downloadedBytes(t, testAPI.downloads, org.id, thisMonth())
	for _, path := range downloadPaths {
		t.Run(path.name, func(t *testing.T) {
			res := send(t, path.request(t, server, tg, org, b.ID))

			wantDownloadLimitRefusal(t, res, sizeOf(archive), sizeOf(archive))
		})
	}
}

func TestBytesNotYetFlushedCountTowardTheLimit(t *testing.T) {
	downloads := newDownloadTally(time.Now)
	server, org := serverCounting(t, downloads, idleTimeout), newTenant(t)
	archive := newArchive()
	tg, b := storedBuild(t, server, org, archive)
	patchOrganisation(t, org, organisation.Patch{DownloadLimit: new(sizeOf(archive))})
	wantStatus(t, send(t, byLink(t, server, tg, org, b.ID)), http.StatusOK)

	res := send(t, byLink(t, server, tg, org, b.ID))

	wantDownloadLimitRefusal(t, res, sizeOf(archive), sizeOf(archive))
}

func TestAtTheLimitOnlyRequestsThatWouldSendBytesAreRefused(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	tg, b := storedBuild(t, server, org, newArchive())
	patchOrganisation(t, org, organisation.Patch{DownloadLimit: new(int64(0))})
	tests := []struct {
		name   string
		method string
		header map[string]string
		status int
	}{
		{"HEAD", http.MethodHead, nil, http.StatusOK},
		{"GET whose If-None-Match matches the build", http.MethodGet, map[string]string{"If-None-Match": `"` + b.SHA256 + `"`}, http.StatusNotModified},
		{"GET whose If-None-Match does not match", http.MethodGet, map[string]string{"If-None-Match": `"other"`}, http.StatusTooManyRequests},
		{"Range resume", http.MethodGet, map[string]string{"Range": "bytes=2-"}, http.StatusTooManyRequests},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := request(t, tt.method, server.URL+downloadLink(t, tg, org.key, b.ID).URL, "", nil)
			for name, value := range tt.header {
				req.Header.Set(name, value)
			}

			res := send(t, req)

			wantStatus(t, res, tt.status)
		})
	}
}

func TestALimitOfZeroRefusesTheFirstDownload(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	tg, b := storedBuild(t, server, org, newArchive())
	patchOrganisation(t, org, organisation.Patch{DownloadLimit: new(int64(0))})

	res := send(t, byLink(t, server, tg, org, b.ID))

	wantDownloadLimitRefusal(t, res, 0, 0)
}

func TestADownloadStartedUnderTheLimitFinishesPastIt(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	tg, b := storedBuild(t, server, org, archive)
	patchOrganisation(t, org, organisation.Patch{DownloadLimit: new(int64(1))})

	res := send(t, byLink(t, server, tg, org, b.ID))

	wantStatus(t, res, http.StatusOK)
	if got := downloadedBytes(t, testAPI.downloads, org.id, thisMonth()); !bytes.Equal(res.body, archive) || got != sizeOf(archive) {
		t.Fatalf("received %d bytes, counted %d, want the whole %d of the build", len(res.body), got, len(archive))
	}
}

func TestBytesOfAnEarlierMonthStayOnThatMonth(t *testing.T) {
	march := time.Date(2020, time.March, 31, 23, 59, 0, 0, time.UTC)
	earlier := newDownloadTally(func() time.Time { return march })
	marchServer, org := serverCounting(t, earlier, idleTimeout), newTenant(t)
	archive := newArchive()
	tg, b := storedBuild(t, marchServer, org, archive)

	wantStatus(t, send(t, byLink(t, marchServer, tg, org, b.ID)), http.StatusOK)

	got := []int64{downloadedBytes(t, earlier, org.id, organisation.MonthOf(march)), downloadedBytes(t, earlier, org.id, thisMonth())}
	if want := []int64{sizeOf(archive), 0}; !reflect.DeepEqual(got, want) {
		t.Fatalf("march, this month = %v, want %v", got, want)
	}
}

type unflushableModels struct {
	model.Repository
	err error
}

func (m unflushableModels) AddDownloadedBytes(context.Context, map[model.MonthlyDownload]int64) error {
	return m.err
}

func TestAFailedFlushKeepsOnlyTheBytesSurelyNotWrittenForTheNextFlush(t *testing.T) {
	tests := []struct {
		name string
		err  error
		kept bool
	}{
		{"surely not written", fmt.Errorf("add downloaded bytes: %w", model.ErrNotWritten), true},
		{"possibly written", errors.New("connection lost after sending"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			downloads := newDownloadTally(time.Now)
			server, org := serverCounting(t, downloads, idleTimeout), newTenant(t)
			archive := newArchive()
			tg, b := storedBuild(t, server, org, archive)
			wantStatus(t, send(t, byLink(t, server, tg, org, b.ID)), http.StatusOK)
			want := int64(0)
			if tt.kept {
				want = sizeOf(archive)
			}

			failed := downloads.flush(context.Background(), unflushableModels{testConfig.Models, tt.err})

			if got := downloadedBytes(t, downloads, org.id, thisMonth()); failed == nil || got != want {
				t.Fatalf("failed flush error = %v, then downloaded bytes = %d, want an error then %d", failed, got, want)
			}
		})
	}
}

func TestADownloadLinkWhoseOrganisationIsNotACanonicalIDIsNotFound(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	tg, b := storedBuild(t, server, org, newArchive())
	link := withParam(t, downloadLink(t, tg, org.key, b.ID).URL, "org", "")
	orgInModelID := strings.Replace(link, "/models/"+tg.modelID, "/models/"+org.id+"%2F"+tg.modelID, 1)

	res := call(t, http.MethodGet, server.URL+orgInModelID, "", nil)

	wantRefusal(t, res, http.StatusNotFound, "not found")
}
