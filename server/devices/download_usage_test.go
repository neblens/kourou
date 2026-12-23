package devices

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
	"sync/atomic"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/server/common/links"
)

func serverCounting(t *testing.T, tally *downloadTally, idle time.Duration) *httptest.Server {
	t.Helper()
	return serverWith(t, testConfig, tally, idle)
}

func serverWith(t *testing.T, cfg Config, tally *downloadTally, idle time.Duration) *httptest.Server {
	t.Helper()
	limits, err := newLimits(cfg)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := links.LoadVerifier(cfg.LinkPublicKeyFile, cfg.ActiveServiceAccounts)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(newHandler(cfg, verifier, idle, limits, tally))
	t.Cleanup(server.Close)
	return server
}

func downloadedBytes(t *testing.T, tally *downloadTally, orgID string, month time.Time) int64 {
	t.Helper()
	ctx := context.Background()
	if err := tally.flush(ctx, testConfig.Downloads); err != nil {
		t.Fatal(err)
	}
	usage, err := testConfig.Downloads.DownloadUsage(ctx, orgID, month, nil)
	if err != nil {
		t.Fatal(err)
	}
	return usage[0].Downloaded
}

func setTagDownloadLimit(t *testing.T, org tenant, tag model.Tag, limit int64) {
	t.Helper()
	if err := model.SetTagLimits(context.Background(), testModels, org.id, tag, model.TagLimits{Download: &limit}); err != nil {
		t.Fatal(err)
	}
}

func tagDownloadedBytes(t *testing.T, tally *downloadTally, orgID string, tag model.Tag) int64 {
	t.Helper()
	ctx := context.Background()
	if err := tally.flush(ctx, testConfig.Downloads); err != nil {
		t.Fatal(err)
	}
	s, err := model.StorageByTag(ctx, testModels, orgID, tag, thisMonth(), thisMonth())
	if err != nil {
		t.Fatal(err)
	}
	return s.Months[0].DownloadedBytes
}

func thisMonth() time.Time {
	return organization.MonthOf(time.Now())
}

func wantDownloadLimitRefusal(t *testing.T, res response, tag model.Tag, limit, downloaded int64) {
	t.Helper()
	subject := ""
	if tag != (model.Tag{}) {
		subject = " for tag " + tag.Key + "=" + tag.Value
	}
	wantRefusal(t, res, http.StatusTooManyRequests, fmt.Sprintf("monthly download limit reached%s: limit of %d bytes, %d downloaded", subject, limit, downloaded))
	now := time.Now()
	want := organization.MonthOf(now).AddDate(0, 1, 0).Sub(now).Seconds()
	// The header is rounded up to a whole second, before the time this check takes to run.
	if got, err := strconv.ParseFloat(res.header.Get("Retry-After"), 64); err != nil || got < want-1 || got > want+2 {
		t.Fatalf("Retry-After = %q, want the %.0f seconds until next UTC month", res.header.Get("Retry-After"), want)
	}
}

func TestAFullDownloadAddsTheBuildSizeToTheCurrentMonth(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()

	res := get(t, downloadLink(server, org, storedBuild(t, org, archive)))

	wantStatus(t, res, http.StatusOK)
	if got := downloadedBytes(t, testDevices.tally, org.id, thisMonth()); got != sizeOf(archive) {
		t.Fatalf("downloaded bytes = %d, want %d", got, sizeOf(archive))
	}
}

func TestADownloadAddsItsBytesToEachTagOfTheModelAndToTheOrganization(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	project, site := model.Tag{Key: "org", Value: "a"}, model.Tag{Key: "site", Value: "lyon"}

	res := get(t, downloadLink(server, org, storedBuild(t, org, archive, project, site)))

	wantStatus(t, res, http.StatusOK)
	got := []int64{downloadedBytes(t, testDevices.tally, org.id, thisMonth()), tagDownloadedBytes(t, testDevices.tally, org.id, project), tagDownloadedBytes(t, testDevices.tally, org.id, site)}
	if want := []int64{sizeOf(archive), sizeOf(archive), sizeOf(archive)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("organization, org=a, site=lyon = %v, want %v", got, want)
	}
}

func TestADownloadAfterATagIsRemovedIsNotCountedForItAndItsEarlierBytesStay(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	tag := model.Tag{Key: "org", Value: "a"}
	s := storedBuild(t, org, archive, tag)
	link := downloadLink(server, org, s)
	wantStatus(t, get(t, link), http.StatusOK)
	if err := model.RemoveTag(context.Background(), testModels, org.id, s.file.ModelID, tag.Key); err != nil {
		t.Fatal(err)
	}

	wantStatus(t, get(t, link), http.StatusOK)

	got := []int64{downloadedBytes(t, testDevices.tally, org.id, thisMonth()), tagDownloadedBytes(t, testDevices.tally, org.id, tag)}
	if want := []int64{2 * sizeOf(archive), sizeOf(archive)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("organization, org=a = %v, want %v", got, want)
	}
}

func TestARangedDownloadAddsTheBytesOfItsRange(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	req := request(t, http.MethodGet, downloadLink(server, org, storedBuild(t, org, newArchive())))
	req.Header.Set("Range", "bytes=2-5")

	res := send(t, req)

	wantStatus(t, res, http.StatusPartialContent)
	if got := downloadedBytes(t, testDevices.tally, org.id, thisMonth()); got != 4 {
		t.Fatalf("downloaded bytes = %d, want 4", got)
	}
}

func TestADownloadCutShortAddsOnlyTheBytesWrittenBeforeTheCut(t *testing.T) {
	tally := newDownloadTally(time.Now)
	server, org := serverCounting(t, tally, idleTimeout), newTenant(t)
	archive := bigArchive(t, 16*mib)
	res, err := http.Get(downloadLink(server, org, storedBuild(t, org, archive)))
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

	if got := downloadedBytes(t, tally, org.id, thisMonth()); got < int64(received) || got >= sizeOf(archive) {
		t.Fatalf("downloaded bytes = %d, want at least the %d received and under the %d of the build", got, received, len(archive))
	}
}

func TestARefusedRangeAHeadANotModifiedOrARefusalAddsNothing(t *testing.T) {
	tests := []struct {
		name             string
		method           string
		header           func(s stored) (string, string)
		downloadLimit    *int64
		tagDownloadLimit *int64
		status           int
	}{
		{"range out of the file", http.MethodGet, func(s stored) (string, string) { return "Range", fmt.Sprintf("bytes=%d-", s.build.Size) }, nil, nil, http.StatusRequestedRangeNotSatisfiable},
		{"HEAD", http.MethodHead, nil, nil, nil, http.StatusOK},
		{"HEAD at the tag's download limit", http.MethodHead, nil, nil, new(int64(0)), http.StatusOK},
		{"GET whose If-None-Match matches the build", http.MethodGet, func(s stored) (string, string) { return "If-None-Match", etag(s.build.SHA256) }, nil, nil, http.StatusNotModified},
		{"GET refused at the download limit", http.MethodGet, nil, new(int64(0)), nil, http.StatusTooManyRequests},
		{"GET refused at the tag's download limit", http.MethodGet, nil, nil, new(int64(0)), http.StatusTooManyRequests},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, org := newServer(t), newTenant(t)
			tag := model.Tag{Key: "org", Value: "a"}
			s := storedBuild(t, org, newArchive(), tag)
			req := request(t, tt.method, downloadLink(server, org, s))
			if tt.header != nil {
				req.Header.Set(tt.header(s))
			}
			if tt.downloadLimit != nil {
				patchOrganization(t, org, organization.Patch{DownloadLimit: tt.downloadLimit})
			}
			if tt.tagDownloadLimit != nil {
				setTagDownloadLimit(t, org, tag, *tt.tagDownloadLimit)
			}

			res := send(t, req)

			wantStatus(t, res, tt.status)
			if got := []int64{downloadedBytes(t, testDevices.tally, org.id, thisMonth()), tagDownloadedBytes(t, testDevices.tally, org.id, tag)}; !reflect.DeepEqual(got, []int64{0, 0}) {
				t.Fatalf("organization, org=a = %v, want none", got)
			}
		})
	}
}

func TestANewDownloadAtTheMonthlyLimitIsRefused(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	link := downloadLink(server, org, storedBuild(t, org, archive))
	patchOrganization(t, org, organization.Patch{DownloadLimit: new(sizeOf(archive))})
	wantStatus(t, get(t, link), http.StatusOK)
	downloadedBytes(t, testDevices.tally, org.id, thisMonth())

	res := get(t, link)

	wantDownloadLimitRefusal(t, res, model.Tag{}, sizeOf(archive), sizeOf(archive))
}

func TestBytesNotYetFlushedCountTowardTheOrganizationsAndATagsLimit(t *testing.T) {
	tag := model.Tag{Key: "org", Value: "a"}
	tests := []struct {
		name    string
		limited model.Tag
		limit   func(t *testing.T, org tenant, limit int64)
	}{
		{"organization", model.Tag{}, func(t *testing.T, org tenant, limit int64) {
			patchOrganization(t, org, organization.Patch{DownloadLimit: &limit})
		}},
		{"tag", tag, func(t *testing.T, org tenant, limit int64) { setTagDownloadLimit(t, org, tag, limit) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, org := serverCounting(t, newDownloadTally(time.Now), idleTimeout), newTenant(t)
			archive := newArchive()
			link := downloadLink(server, org, storedBuild(t, org, archive, tag))
			tt.limit(t, org, sizeOf(archive))
			wantStatus(t, get(t, link), http.StatusOK)

			res := get(t, link)

			wantDownloadLimitRefusal(t, res, tt.limited, sizeOf(archive), sizeOf(archive))
		})
	}
}

func TestANewDownloadAtATagsLimitIsRefusedNamingItWhileAnotherTagsModelDownloads(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	a, b := model.Tag{Key: "org", Value: "a"}, model.Tag{Key: "org", Value: "b"}
	limited := downloadLink(server, org, storedBuild(t, org, archive, a))
	other := downloadLink(server, org, storedBuild(t, org, archive, b))
	setTagDownloadLimit(t, org, a, sizeOf(archive))
	wantStatus(t, get(t, limited), http.StatusOK)
	downloadedBytes(t, testDevices.tally, org.id, thisMonth())

	refused := get(t, limited)
	downloaded := get(t, other)

	wantDownloadLimitRefusal(t, refused, a, sizeOf(archive), sizeOf(archive))
	wantStatus(t, downloaded, http.StatusOK)
}

func TestOnlyTheTagAtItsLimitIsNamedAmongTheModelsTags(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	project, site := model.Tag{Key: "org", Value: "a"}, model.Tag{Key: "site", Value: "lyon"}
	link := downloadLink(server, org, storedBuild(t, org, newArchive(), project, site))
	setTagDownloadLimit(t, org, project, 1<<30)
	setTagDownloadLimit(t, org, site, 0)

	res := get(t, link)

	wantDownloadLimitRefusal(t, res, site, 0, 0)
}

func TestATagsDownloadLimitRefusesNoLongerNextMonth(t *testing.T) {
	var clock atomic.Pointer[time.Time]
	clock.Store(new(time.Now()))
	server, org := serverCounting(t, newDownloadTally(func() time.Time { return *clock.Load() }), idleTimeout), newTenant(t)
	archive := newArchive()
	tag := model.Tag{Key: "org", Value: "a"}
	link := downloadLink(server, org, storedBuild(t, org, archive, tag))
	setTagDownloadLimit(t, org, tag, sizeOf(archive))
	wantStatus(t, get(t, link), http.StatusOK)
	clock.Store(new(thisMonth().AddDate(0, 1, 0)))

	res := get(t, link)

	wantStatus(t, res, http.StatusOK)
}

func TestATagsDownloadLimitSetBackToUnlimitedRefusesNothing(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	tag := model.Tag{Key: "org", Value: "a"}
	link := downloadLink(server, org, storedBuild(t, org, newArchive(), tag))
	setTagDownloadLimit(t, org, tag, 0)
	wantStatus(t, get(t, link), http.StatusTooManyRequests)
	setTagDownloadLimit(t, org, tag, organization.Unlimited)

	res := get(t, link)

	wantStatus(t, res, http.StatusOK)
}

func TestAtTheLimitOnlyRequestsThatWouldSendBytesAreRefused(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	s := storedBuild(t, org, newArchive())
	patchOrganization(t, org, organization.Patch{DownloadLimit: new(int64(0))})
	tests := []struct {
		name   string
		method string
		header map[string]string
		status int
	}{
		{"HEAD", http.MethodHead, nil, http.StatusOK},
		{"GET whose If-None-Match matches the build", http.MethodGet, map[string]string{"If-None-Match": `"` + s.build.SHA256 + `"`}, http.StatusNotModified},
		{"GET whose If-None-Match lists the build after another tag", http.MethodGet, map[string]string{"If-None-Match": `"a", "` + s.build.SHA256 + `"`}, http.StatusNotModified},
		{"GET whose If-None-Match lists the build after a malformed entry", http.MethodGet, map[string]string{"If-None-Match": `x, "` + s.build.SHA256 + `"`}, http.StatusTooManyRequests},
		{"GET whose If-None-Match starts with a non-breaking space", http.MethodGet, map[string]string{"If-None-Match": "\u00a0\"" + s.build.SHA256 + `"`}, http.StatusTooManyRequests},
		{"Range resume", http.MethodGet, map[string]string{"Range": "bytes=2-"}, http.StatusTooManyRequests},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := request(t, tt.method, downloadLink(server, org, s))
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
	link := downloadLink(server, org, storedBuild(t, org, newArchive()))
	patchOrganization(t, org, organization.Patch{DownloadLimit: new(int64(0))})

	res := get(t, link)

	wantDownloadLimitRefusal(t, res, model.Tag{}, 0, 0)
}

func TestADownloadStartedUnderTheLimitFinishesPastIt(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	archive := newArchive()
	link := downloadLink(server, org, storedBuild(t, org, archive))
	patchOrganization(t, org, organization.Patch{DownloadLimit: new(int64(1))})

	res := get(t, link)

	wantStatus(t, res, http.StatusOK)
	if got := downloadedBytes(t, testDevices.tally, org.id, thisMonth()); !bytes.Equal(res.body, archive) || got != sizeOf(archive) {
		t.Fatalf("received %d bytes, counted %d, want the whole %d of the build", len(res.body), got, len(archive))
	}
}

func TestBytesOfAnEarlierMonthStayOnThatMonth(t *testing.T) {
	march := time.Date(2020, time.March, 31, 23, 59, 0, 0, time.UTC)
	earlier := newDownloadTally(func() time.Time { return march })
	marchServer, org := serverCounting(t, earlier, idleTimeout), newTenant(t)
	archive := newArchive()

	wantStatus(t, get(t, downloadLink(marchServer, org, storedBuild(t, org, archive))), http.StatusOK)

	got := []int64{downloadedBytes(t, earlier, org.id, organization.MonthOf(march)), downloadedBytes(t, earlier, org.id, thisMonth())}
	if want := []int64{sizeOf(archive), 0}; !reflect.DeepEqual(got, want) {
		t.Fatalf("march, this month = %v, want %v", got, want)
	}
}

type unflushableDownloads struct {
	downloads
	err error
}

func (d unflushableDownloads) AddDownloadedBytes(context.Context, map[model.MonthlyDownload]int64) error {
	return d.err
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
			tally := newDownloadTally(time.Now)
			server, org := serverCounting(t, tally, idleTimeout), newTenant(t)
			archive := newArchive()
			tag := model.Tag{Key: "org", Value: "a"}
			wantStatus(t, get(t, downloadLink(server, org, storedBuild(t, org, archive, tag))), http.StatusOK)
			want := []int64{0, 0}
			if tt.kept {
				want = []int64{sizeOf(archive), sizeOf(archive)}
			}

			failed := tally.flush(context.Background(), unflushableDownloads{testConfig.Downloads, tt.err})

			if got := []int64{downloadedBytes(t, tally, org.id, thisMonth()), tagDownloadedBytes(t, tally, org.id, tag)}; failed == nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("failed flush error = %v, then organization, org=a = %v, want an error then %v", failed, got, want)
			}
		})
	}
}

type countedReads struct {
	model.FileReader
	gets atomic.Int64
}

func (c *countedReads) Get(ctx context.Context, key string, offset int64) (io.ReadCloser, error) {
	c.gets.Add(1)
	return c.FileReader.Get(ctx, key, offset)
}

func TestADownloadRefusedAtTheLimitReadsNoStoredObject(t *testing.T) {
	storage := &countedReads{FileReader: testBucket}
	cfg := testConfig
	cfg.Storage = everywhere(storage)
	server, org := serverWith(t, cfg, newDownloadTally(time.Now), idleTimeout), newTenant(t)
	link := downloadLink(server, org, storedBuild(t, org, newArchive()))
	patchOrganization(t, org, organization.Patch{DownloadLimit: new(int64(0))})

	res := get(t, link)

	wantDownloadLimitRefusal(t, res, model.Tag{}, 0, 0)
	if gets := storage.gets.Load(); gets != 0 {
		t.Fatalf("storage reads = %d, want none", gets)
	}
}
