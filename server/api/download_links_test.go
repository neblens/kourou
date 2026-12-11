package api

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/links"
)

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

func TestADownloadLinkIsMintedOnTheDevicesURLForTheBuildAndTheAccountThatMintedIt(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	tg := newTarget(t, server, org)
	b := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))
	f := model.FileRef{ModelID: tg.modelID, VersionID: tg.versionID, BuildID: b.ID}

	link := downloadLink(t, tg, org.key, b.ID)

	minted, err := url.Parse(link.URL)
	if err != nil || !strings.HasPrefix(link.URL, testDevicesURL+"/v1/") || minted.Path != "/kourou/devices"+links.Path(f) {
		t.Fatalf("link = %q (%v), want %s%s with its query", link.URL, err, testDevicesURL, links.Path(f))
	}
	got, err := testSigner.Verifier(testConfig.ActiveServiceAccounts).Check(t.Context(), links.Download, f, minted.Query(), time.Now())
	want := links.Link{Purpose: links.Download, OrganizationID: org.id, ServiceAccountID: org.serviceAccountID, File: f, ExpiresAt: link.ExpiresAt}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("link verifies as %+v (%v), want %+v", got, err, want)
	}
}

func TestADownloadLinkMintedWithoutALifetimeLastsAnHour(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	tg := newTarget(t, server, org)
	b := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))
	target, err := url.Parse(tg.resource(b.ID) + "/links")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name          string
		contentLength int64
	}{
		{"no body", 0},
		{"empty chunked body", -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, target.Path, strings.NewReader(""))
			req.ContentLength = tt.contentLength
			req.Header.Set("Authorization", "Bearer "+org.key)
			before := time.Now().Truncate(time.Second)
			rec := httptest.NewRecorder()

			testAPI.handler.ServeHTTP(rec, req)

			res := response{status: rec.Code, header: rec.Header(), body: rec.Body.Bytes()}
			wantStatus(t, res, http.StatusCreated)
			got := decode[signedLink](t, res).ExpiresAt
			if earliest, latest := before.Add(time.Hour), time.Now().Add(time.Hour); got.Before(earliest) || got.After(latest) {
				t.Fatalf("expires_at = %v, want between %v and %v", got, earliest, latest)
			}
		})
	}
}

func TestMintingADownloadLinkIsRefused(t *testing.T) {
	server, org, other := newServer(t), newTenant(t), newTenant(t)
	tg := newTarget(t, server, org)
	b := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))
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
		{"another organization's build", other.key, b.ID, nil, http.StatusNotFound, "not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := mintLink(t, tg, tt.key, tt.buildID, tt.body)

			wantRefusal(t, res, tt.status, tt.reason)
		})
	}
}

func TestTheServicesAPIServesNoFile(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	tg := newTarget(t, server, org)
	b := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))
	_, query, _ := strings.Cut(downloadLink(t, tg, org.key, b.ID).URL, "?")
	file := tg.resource(b.ID) + "/file"
	tests := []struct {
		name string
		key  string
		url  string
	}{
		{"with a key", org.key, file},
		{"with a download link", "", file + "?" + query},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantStatus(t, call(t, http.MethodGet, tt.url, tt.key, nil), http.StatusNotFound)
		})
	}
}

func TestUnversionedRoutesAreNotFound(t *testing.T) {
	server, org := newServer(t), newTenant(t)

	res := call(t, http.MethodGet, server.URL+"/models", org.key, nil)

	wantRefusal(t, res, http.StatusNotFound, "not found")
}

func TestADownloadLinkDropsEveryTrailingSlashOfTheDevicesURL(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	tg := newTarget(t, server, org)
	b := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))
	tests := []struct {
		devicesURL, want string
	}{
		{"https://devices.example.com//", "https://devices.example.com/v1/"},
		{"https://apis.example.com/kourou/devices//", "https://apis.example.com/kourou/devices/v1/"},
	}
	for _, tt := range tests {
		t.Run(tt.devicesURL, func(t *testing.T) {
			cfg := testConfig
			cfg.DevicesURL = tt.devicesURL
			other := newServerWith(t, cfg)

			res := call(t, http.MethodPost, other.URL+strings.TrimPrefix(tg.resource(b.ID), server.URL)+"/links", org.key, nil)

			wantStatus(t, res, http.StatusCreated)
			if link := decode[signedLink](t, res); !strings.HasPrefix(link.URL, tt.want) {
				t.Fatalf("link = %q, want it to start with %q", strings.SplitN(link.URL, "?", 2)[0], tt.want)
			}
		})
	}
}
