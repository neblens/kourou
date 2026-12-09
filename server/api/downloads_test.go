package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func storedBuild(t *testing.T, server *httptest.Server, org tenant, content []byte) (target, model.Build) {
	t.Helper()
	tg := newTarget(t, server, org)
	return tg, decode[model.Build](t, tg.upload(t, server, org.key, content))
}

func fileRefOf(tg target, buildID string) model.FileRef {
	return model.FileRef{ModelID: tg.modelID, VersionID: tg.versionID, BuildID: buildID}
}

func mintLink(t *testing.T, tg target, key, buildID string, body any) response {
	t.Helper()
	return call(t, http.MethodPost, tg.resource(buildID)+"/links", key, body)
}

func downloadLink(t *testing.T, tg target, key, buildID string) signedLink {
	t.Helper()
	res := mintLink(t, tg, key, buildID, nil)
	wantStatus(t, res, http.StatusCreated)
	return decode[signedLink](t, res)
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

func wantExpiry(t *testing.T, got, before time.Time, lifetime time.Duration) {
	t.Helper()
	if earliest, latest := before.Add(lifetime), time.Now().Add(lifetime); got.Before(earliest) || got.After(latest) {
		t.Fatalf("expires_at = %v, want between %v and %v", got, earliest, latest)
	}
}

func TestADownloadLinkFetchesTheStoredBuildWithNoKey(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	tg, b := storedBuild(t, server, org, archive)
	link := downloadLink(t, tg, org.key, b.ID)

	res := call(t, http.MethodGet, server.URL+link.URL, "", nil)

	wantStatus(t, res, http.StatusOK)
	headers := map[string]string{}
	for _, name := range []string{"Accept-Ranges", "Content-Type", "Etag", "Kourou-Sha256"} {
		headers[name] = res.header.Get(name)
	}
	want := map[string]string{"Accept-Ranges": "bytes", "Content-Type": "application/octet-stream", "Etag": `"` + checksum(archive) + `"`, "Kourou-Sha256": b.SHA256}
	if !bytes.Equal(res.body, archive) || !reflect.DeepEqual(headers, want) {
		t.Fatalf("downloaded %q with %v, want %q with %v", res.body, headers, archive, want)
	}
}

func TestADownloadLinkMintedWithoutALifetimeLastsAnHour(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	tg, b := storedBuild(t, server, org, newArchive())
	before := time.Now().Truncate(time.Second)

	link := downloadLink(t, tg, org.key, b.ID)

	wantExpiry(t, link.ExpiresAt, before, time.Hour)
}

func TestACutDownloadResumesWithARangeOnTheSameLink(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := bigArchive(t, mib)
	tg, b := storedBuild(t, server, org, archive)
	link := server.URL + downloadLink(t, tg, org.key, b.ID).URL
	half := len(archive) / 2
	cut, err := http.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	first := make([]byte, half)
	_, err = io.ReadFull(cut.Body, first)
	_ = cut.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	req := request(t, http.MethodGet, link, "", nil)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-", half))

	rest := send(t, req)

	wantStatus(t, rest, http.StatusPartialContent)
	wantRange := fmt.Sprintf("bytes %d-%d/%d", half, len(archive)-1, len(archive))
	if got := rest.header.Get("Content-Range"); got != wantRange || !bytes.Equal(append(first, rest.body...), archive) {
		t.Fatalf("resumed %d bytes with Content-Range %q, want the last %d with %q completing the build", len(rest.body), got, len(archive)-half, wantRange)
	}
}

func TestADownloadWhoseDeviceStopsReadingIsCutAfterTheIdleTimeout(t *testing.T) {
	const idle = 100 * time.Millisecond
	limits, err := newLimits(testConfig)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(newHandler(testConfig, testMaxFileSize, idle, limits))
	t.Cleanup(server.Close)
	org := newTenant(t)
	archive := bigArchive(t, 16*mib)
	tg, b := storedBuild(t, server, org, archive)
	res, err := http.Get(server.URL + downloadLink(t, tg, org.key, b.ID).URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()

	time.Sleep(10 * idle)
	got, err := io.ReadAll(res.Body)

	if err == nil || len(got) >= len(archive) {
		t.Fatalf("read %d of %d bytes with err %v, want the body cut short", len(got), len(archive), err)
	}
}

func TestTwoHundredDevicesDownloadingThroughOneLinkAllReceiveTheBuildWhole(t *testing.T) {
	const devices = 200
	server, org := newServer(t), newTenant(t)
	archive := bigArchive(t, 128<<10)
	tg, b := storedBuild(t, server, org, archive)
	link := server.URL + downloadLink(t, tg, org.key, b.ID).URL
	failures := make([]error, devices)

	var wg sync.WaitGroup
	for i := range devices {
		wg.Go(func() {
			res, err := http.Get(link)
			if err != nil {
				failures[i] = err
				return
			}
			defer func() { _ = res.Body.Close() }()
			got, err := io.ReadAll(res.Body)
			if err != nil || res.StatusCode != http.StatusOK || !bytes.Equal(got, archive) {
				failures[i] = fmt.Errorf("status %d, %d bytes, err %v", res.StatusCode, len(got), err)
			}
		})
	}
	wg.Wait()

	for i, err := range failures {
		if err != nil {
			t.Fatalf("device %d: %v, want the %d bytes whole", i, err, len(archive))
		}
	}
}

func TestAnInvalidDownloadLinkIsRefused(t *testing.T) {
	server, org, other := newServer(t), newTenant(t), newTenant(t)
	tg, b := storedBuild(t, server, org, newArchive())
	sibling := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))
	link := downloadLink(t, tg, org.key, b.ID).URL
	siblingLink := downloadLink(t, tg, org.key, sibling.ID).URL
	uploadContent := newArchive()
	upload := tg.start(t, org.key, uploadContent)
	wantStatus(t, put(t, server, upload.URL, uploadContent), http.StatusCreated)
	expired := newLinks(testLinkKey, downloadPurpose).url(org.id, fileRefOf(tg, b.ID), time.Now().Add(-time.Minute))
	tests := []struct {
		name string
		link string
	}{
		{"expired", expired},
		{"altered signature", withParam(t, link, "signature", strings.Repeat("0", 64))},
		{"altered organisation", withParam(t, link, "org", other.id)},
		{"another build's link", withQueryOf(link, siblingLink)},
		{"upload link", upload.URL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodGet, server.URL+tt.link, "", nil)

			wantRefusal(t, res, http.StatusForbidden, "invalid or expired link")
		})
	}
}

func TestMintingADownloadLinkIsRefused(t *testing.T) {
	server, org, other := newServer(t), newTenant(t), newTenant(t)
	tg, b := storedBuild(t, server, org, newArchive())
	unfinished := tg.start(t, org.key, newArchive())
	outOfBounds := "invalid lifetime: link lifetime must be 60 to 86400 seconds"
	tests := []struct {
		name    string
		key     string
		buildID string
		body    any
		status  int
		reason  string
	}{
		{"lifetime under a minute", org.key, b.ID, map[string]int{"lifetime": 59}, http.StatusBadRequest, outOfBounds},
		{"lifetime over a day", org.key, b.ID, map[string]int{"lifetime": 86401}, http.StatusBadRequest, outOfBounds},
		{"unfinished build", org.key, unfinished.ID, nil, http.StatusNotFound, "not found"},
		{"another organisation's build", other.key, b.ID, nil, http.StatusNotFound, "not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := mintLink(t, tg, tt.key, tt.buildID, tt.body)

			wantRefusal(t, res, tt.status, tt.reason)
		})
	}
}

type unreadableStorage struct{ model.Storage }

func (unreadableStorage) Get(context.Context, string, int64) (io.ReadCloser, error) {
	return nil, errors.New("storage unreachable")
}

func TestHeadOnADownloadLinkAnswersTheHeadersWithNoBody(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	tg, b := storedBuild(t, server, org, archive)
	link := downloadLink(t, tg, org.key, b.ID)

	res := call(t, http.MethodHead, server.URL+link.URL, "", nil)

	wantStatus(t, res, http.StatusOK)
	got := []string{res.header.Get("Content-Length"), res.header.Get("Kourou-Sha256"), string(res.body)}
	if want := []string{strconv.Itoa(len(archive)), b.SHA256, ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("HEAD = %q, want %q", got, want)
	}
}

func TestADownloadWithAKeyAnswersARangeWithThatSlice(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	tg, b := storedBuild(t, server, org, archive)
	req := request(t, http.MethodGet, tg.resource(b.ID)+"/file", org.key, nil)
	req.Header.Set("Range", "bytes=2-5")

	res := send(t, req)

	wantStatus(t, res, http.StatusPartialContent)
	wantRange := fmt.Sprintf("bytes 2-5/%d", len(archive))
	if got := res.header.Get("Content-Range"); got != wantRange || !bytes.Equal(res.body, archive[2:6]) {
		t.Fatalf("got %q with Content-Range %q, want %q with %q", res.body, got, archive[2:6], wantRange)
	}
}

func TestADownloadAskingForSeveralRangesGetsTheWholeFile(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	tg, b := storedBuild(t, server, org, archive)
	req := request(t, http.MethodGet, server.URL+downloadLink(t, tg, org.key, b.ID).URL, "", nil)
	req.Header.Set("Range", "bytes=0-0,2-2,4-4")

	res := send(t, req)

	wantStatus(t, res, http.StatusOK)
	if !bytes.Equal(res.body, archive) {
		t.Fatalf("got %d bytes, want the %d of the build", len(res.body), len(archive))
	}
}

func TestADownloadRangeOutOfTheFileIsRefusedWithAJSONError(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	tg, b := storedBuild(t, server, org, archive)
	req := request(t, http.MethodGet, server.URL+downloadLink(t, tg, org.key, b.ID).URL, "", nil)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-", len(archive)))

	res := send(t, req)

	wantRefusal(t, res, http.StatusRequestedRangeNotSatisfiable, "range not satisfiable")
	if got, want := res.header.Get("Content-Range"), fmt.Sprintf("bytes */%d", len(archive)); got != want {
		t.Fatalf("Content-Range = %q, want %q", got, want)
	}
}

func TestADownloadTheStorageCannotServeAnswersAnInternalError(t *testing.T) {
	cfg := testConfig
	cfg.Storage = unreadableStorage{testConfig.Storage}
	server, org := newServerWith(t, cfg), newTenant(t)
	tg, b := storedBuild(t, server, org, newArchive())

	res := call(t, http.MethodGet, server.URL+downloadLink(t, tg, org.key, b.ID).URL, "", nil)

	wantRefusal(t, res, http.StatusInternalServerError, "internal error")
}

func TestADownloadLinkOutlivesTheWithdrawalOfTheAccountThatMintedIt(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	tg, b := storedBuild(t, server, org, archive)
	link := downloadLink(t, tg, org.key, b.ID)
	if err := serviceaccount.Withdraw(context.Background(), testOwner.ServiceAccounts(), org.id, org.serviceAccountID); err != nil {
		t.Fatal(err)
	}

	res := call(t, http.MethodGet, server.URL+link.URL, "", nil)

	wantStatus(t, res, http.StatusOK)
	if !bytes.Equal(res.body, archive) {
		t.Fatalf("got %d bytes, want the %d of the build", len(res.body), len(archive))
	}
}

func TestADownloadLinkMintedWithAnEmptyChunkedBodyLastsAnHour(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	tg, b := storedBuild(t, server, org, newArchive())
	target, err := url.Parse(tg.resource(b.ID) + "/links")
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, target.Path, strings.NewReader(""))
	req.ContentLength = -1
	req.Header.Set("Authorization", "Bearer "+org.key)
	before := time.Now().Truncate(time.Second)
	rec := httptest.NewRecorder()

	testAPI.handler.ServeHTTP(rec, req)

	res := response{status: rec.Code, header: rec.Header(), body: rec.Body.Bytes()}
	wantStatus(t, res, http.StatusCreated)
	wantExpiry(t, decode[signedLink](t, res).ExpiresAt, before, time.Hour)
}
