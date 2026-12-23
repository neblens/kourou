package devices

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/links"
)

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

func wantBuild(t *testing.T, res response, archive []byte) {
	t.Helper()
	wantStatus(t, res, http.StatusOK)
	if !bytes.Equal(res.body, archive) {
		t.Fatalf("got %d bytes, want the %d of the build", len(res.body), len(archive))
	}
}

func wantInvalidLink(t *testing.T, res response) {
	t.Helper()
	wantRefusal(t, res, http.StatusForbidden, "invalid or expired link")
}

func TestADownloadLinkFetchesTheStoredBuildWithNoKey(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	s := storedBuild(t, org, archive)

	res := get(t, downloadLink(server, org, s))

	wantStatus(t, res, http.StatusOK)
	headers := map[string]string{}
	for _, name := range []string{"Accept-Ranges", "Content-Type", "Etag", "Kourou-Sha256"} {
		headers[name] = res.header.Get(name)
	}
	want := map[string]string{"Accept-Ranges": "bytes", "Content-Type": "application/octet-stream", "Etag": `"` + checksum(archive) + `"`, "Kourou-Sha256": s.build.SHA256}
	if !bytes.Equal(res.body, archive) || !reflect.DeepEqual(headers, want) {
		t.Fatalf("downloaded %q with %v, want %q with %v", res.body, headers, archive, want)
	}
}

func TestOnlyTheFileRouteAndTheHealthCheckAnswer(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	s := storedBuild(t, org, newArchive())
	link := downloadLink(server, org, s)
	file := strings.TrimPrefix(strings.SplitN(link, "?", 2)[0], server.URL)
	_, query, _ := strings.Cut(link, "?")
	tests := []struct {
		name   string
		method string
		path   string
	}{
		{"list models", http.MethodGet, "/v1/models"},
		{"read a version", http.MethodGet, strings.TrimSuffix(file, "/builds/"+s.build.ID+"/file")},
		{"mint a link", http.MethodPost, strings.TrimSuffix(file, "/file") + "/links"},
		{"upload a chunk", http.MethodPut, file + "?" + query},
		{"unversioned file route", http.MethodGet, strings.TrimPrefix(file, "/v1") + "?" + query},
		{"admin route", http.MethodGet, "/admin/organizations"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := send(t, request(t, tt.method, server.URL+tt.path))

			wantRefusal(t, res, http.StatusNotFound, "not found")
		})
	}
	wantStatus(t, get(t, server.URL+"/healthz"), http.StatusNoContent)
}

func TestACutDownloadResumesOnTheSameLinkAnnouncingTheWholeFilesChecksum(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := bigArchive(t, mib)
	link := downloadLink(server, org, storedBuild(t, org, archive))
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
	req := request(t, http.MethodGet, link)
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-", half))

	rest := send(t, req)

	wantStatus(t, rest, http.StatusPartialContent)
	got := []string{rest.header.Get("Content-Range"), rest.header.Get("Kourou-Sha256"), rest.header.Get("Etag")}
	want := []string{fmt.Sprintf("bytes %d-%d/%d", half, len(archive)-1, len(archive)), checksum(archive), `"` + checksum(archive) + `"`}
	if !reflect.DeepEqual(got, want) || !bytes.Equal(append(first, rest.body...), archive) {
		t.Fatalf("resumed %d bytes with Content-Range, Kourou-Sha256 and ETag %q, want the last %d with %q completing the build", len(rest.body), got, len(archive)-half, want)
	}
}

func TestADownloadWhoseDeviceStopsReadingIsCutAfterTheIdleTimeout(t *testing.T) {
	const idle = 100 * time.Millisecond
	server, org := serverCounting(t, newDownloadTally(time.Now), idle), newTenant(t)
	archive := bigArchive(t, 16*mib)
	res, err := http.Get(downloadLink(server, org, storedBuild(t, org, archive)))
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
	site := model.Tag{Key: "site", Value: "lyon"}
	link := downloadLink(server, org, storedBuild(t, org, archive, model.Tag{Key: "org", Value: "a"}, site))
	setTagDownloadLimit(t, org, site, 1<<40)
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
	s, sibling := storedBuild(t, org, newArchive()), storedBuild(t, org, newArchive())
	link := downloadLink(server, org, s)
	formerHMAC := server.URL + links.Path(s.file) + "?" + url.Values{"expires": {strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)}, "org": {org.id}, "signature": {strings.Repeat("0", 64)}}.Encode()
	orgInModelID := withParam(t, strings.Replace(link, "/models/"+s.file.ModelID, "/models/"+org.id+"%2F"+s.file.ModelID, 1), "org", "")
	tests := []struct {
		name string
		link string
	}{
		{"expired", server.URL + linkTo(org, org.serviceAccountID, s.file, links.Download, time.Now().Add(-time.Minute))},
		{"altered signature", withParam(t, link, "signature", strings.Repeat("A", 3227))},
		{"altered organization", withParam(t, link, "org", other.id)},
		{"altered service account", withParam(t, link, "account", other.serviceAccountID)},
		{"altered expiry", withParam(t, link, "expires", strconv.FormatInt(time.Now().Add(2*time.Hour).Unix(), 10))},
		{"another build's link", withQueryOf(link, downloadLink(server, org, sibling))},
		{"organization shifted into the model ID", orgInModelID},
		{"upload link", server.URL + linkTo(org, org.serviceAccountID, s.file, links.Upload, time.Now().Add(time.Hour))},
		{"link minted before the update", formerHMAC},
		{"no link at all", server.URL + links.Path(s.file)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantInvalidLink(t, get(t, tt.link))
		})
	}
}

func TestADownloadWithOnlyAServiceAccountKeyIsRefusedAsAnInvalidLink(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	s := storedBuild(t, org, newArchive())
	req := request(t, http.MethodGet, server.URL+links.Path(s.file))
	req.Header.Set("Authorization", "Bearer kou_"+strings.Repeat("0", 64))

	wantInvalidLink(t, send(t, req))
}

func TestADownloadLinkIsRefusedOnceItsServiceAccountIsWithdrawn(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	link := downloadLink(server, org, storedBuild(t, org, newArchive()))
	withdraw(t, org, org.serviceAccountID)

	wantInvalidLink(t, get(t, link))
}

func TestADownloadRunningWhenItsServiceAccountIsWithdrawnFinishesButItsResumeIsRefused(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := bigArchive(t, mib)
	link := downloadLink(server, org, storedBuild(t, org, archive))
	running, err := http.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = running.Body.Close() }()
	first := make([]byte, len(archive)/2)
	if _, err := io.ReadFull(running.Body, first); err != nil {
		t.Fatal(err)
	}

	withdraw(t, org, org.serviceAccountID)
	rest, err := io.ReadAll(running.Body)
	resume := request(t, http.MethodGet, link)
	resume.Header.Set("Range", fmt.Sprintf("bytes=%d-", len(first)))

	if err != nil || !bytes.Equal(append(first, rest...), archive) {
		t.Fatalf("running download read %d bytes (err %v), want the %d of the build", len(first)+len(rest), err, len(archive))
	}
	wantInvalidLink(t, send(t, resume))
}

func TestWithdrawingAServiceAccountLeavesTheLinksOfTheOtherAccountsWorking(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	s := storedBuild(t, org, archive)
	rotated := newServiceAccount(t, org.id)
	oldLink := downloadLink(server, org, s)
	newLink := server.URL + linkTo(org, rotated, s.file, links.Download, time.Now().Add(time.Hour))

	withdraw(t, org, org.serviceAccountID)

	wantInvalidLink(t, get(t, oldLink))
	wantBuild(t, get(t, newLink), archive)
}

type unreadableStorage struct{ model.FileReader }

func (unreadableStorage) Get(context.Context, string, int64) (io.ReadCloser, error) {
	return nil, errors.New("storage unreachable")
}

func everywhere(r model.FileReader) model.Resolver[model.FileReader] {
	return func(context.Context, string) (model.FileReader, error) { return r, nil }
}

func TestHeadOnADownloadLinkAnswersTheHeadersWithNoBody(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	s := storedBuild(t, org, archive)

	res := send(t, request(t, http.MethodHead, downloadLink(server, org, s)))

	wantStatus(t, res, http.StatusOK)
	got := []string{res.header.Get("Content-Length"), res.header.Get("Kourou-Sha256"), string(res.body)}
	if want := []string{strconv.Itoa(len(archive)), s.build.SHA256, ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("HEAD = %q, want %q", got, want)
	}
}

func TestADownloadAskingForSeveralRangesGetsTheWholeFile(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	req := request(t, http.MethodGet, downloadLink(server, org, storedBuild(t, org, archive)))
	req.Header.Set("Range", "bytes=0-0,2-2,4-4")

	wantBuild(t, send(t, req), archive)
}

func TestADownloadRangeOutOfTheFileIsRefusedWithAJSONError(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	req := request(t, http.MethodGet, downloadLink(server, org, storedBuild(t, org, archive)))
	req.Header.Set("Range", fmt.Sprintf("bytes=%d-", len(archive)))

	res := send(t, req)

	wantRefusal(t, res, http.StatusRequestedRangeNotSatisfiable, "range not satisfiable")
	if got, want := res.header.Get("Content-Range"), fmt.Sprintf("bytes */%d", len(archive)); got != want {
		t.Fatalf("Content-Range = %q, want %q", got, want)
	}
}

func TestADownloadTheStorageCannotServeAnswersAnInternalError(t *testing.T) {
	cfg := testConfig
	cfg.Storage = everywhere(unreadableStorage{testBucket})
	server, org := newServerWith(t, cfg), newTenant(t)

	res := get(t, downloadLink(server, org, storedBuild(t, org, newArchive())))

	wantRefusal(t, res, http.StatusInternalServerError, "internal error")
}
