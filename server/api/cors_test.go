package api

import (
	"cmp"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const (
	listedOrigin   = "https://platform.example.com"
	unlistedOrigin = "https://elsewhere.example.com"
)

func newServerAllowing(t *testing.T, origins string) *httptest.Server {
	t.Helper()
	cfg := testConfig
	cfg.UploadOrigins = origins
	return newServerWith(t, cfg)
}

func fromOrigin(req *http.Request, origin string) *http.Request {
	req.Header.Set("Origin", origin)
	return req
}

func accessControl(h http.Header) http.Header {
	out := http.Header{}
	for key, values := range h {
		if strings.HasPrefix(key, "Access-Control-") {
			out[key] = values
		}
	}
	return out
}

func wantCORS(t *testing.T, res response, want http.Header) {
	t.Helper()
	if got := accessControl(res.header); !reflect.DeepEqual(got, want) {
		t.Fatalf("CORS headers = %v, want %v", got, want)
	}
	if got := res.header.Get("Vary"); got != "Origin" {
		t.Fatalf("Vary = %q, want Origin", got)
	}
}

func TestAListedOriginPreflightsAChunkWithoutALink(t *testing.T) {
	server, org := newServerAllowing(t, "http://localhost:5173, "+listedOrigin), newTenant(t)
	upload := newTarget(t, server, org).start(t, org.key, newArchive())
	path, _, _ := strings.Cut(upload.URL, "?")

	res := send(t, fromOrigin(request(t, http.MethodOptions, server.URL+path, "", nil), listedOrigin))

	wantStatus(t, res, http.StatusNoContent)
	wantCORS(t, res, http.Header{
		"Access-Control-Allow-Origin":  {listedOrigin},
		"Access-Control-Allow-Methods": {"PUT"},
		"Access-Control-Allow-Headers": {"Content-Range, Content-Type"},
		"Access-Control-Max-Age":       {"600"},
	})
}

func TestEveryChunkAnswerToAListedOriginLetsItReadRangeAndRetryAfter(t *testing.T) {
	server, org := newServerAllowing(t, listedOrigin), newTenant(t)
	tg := newTarget(t, server, org)
	tests := []struct {
		name   string
		link   func(link string) string
		status int
	}{
		{"stored", func(link string) string { return link }, http.StatusCreated},
		{"refused for an invalid link", func(link string) string { return withParam(t, link, "signature", strings.Repeat("A", 3227)) }, http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive := newArchive()
			link := tt.link(tg.start(t, org.key, archive).URL)

			res := send(t, fromOrigin(chunkRequest(t, server, link, 0, len(archive), archive), listedOrigin))

			wantStatus(t, res, tt.status)
			wantCORS(t, res, http.Header{
				"Access-Control-Allow-Origin":   {listedOrigin},
				"Access-Control-Expose-Headers": {"Range, Retry-After"},
			})
		})
	}
}

func TestOnlyAListedOriginOnTheChunkRouteGetsCORSHeaders(t *testing.T) {
	listing, none, org := newServerAllowing(t, listedOrigin), newServer(t), newTenant(t)
	tests := []struct {
		name   string
		server *httptest.Server
		method string
		origin string
		path   string
	}{
		{"chunk from an unlisted origin", listing, http.MethodPut, unlistedOrigin, ""},
		{"preflight from an unlisted origin", listing, http.MethodOptions, unlistedOrigin, ""},
		{"another route from a listed origin", listing, http.MethodGet, listedOrigin, "/v1/models"},
		{"chunk with no origin listed", none, http.MethodPut, listedOrigin, ""},
		{"preflight with no origin listed", none, http.MethodOptions, listedOrigin, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive := newArchive()
			path := cmp.Or(tt.path, newTarget(t, tt.server, org).start(t, org.key, archive).URL)
			req := request(t, tt.method, tt.server.URL+path, org.key, nil)
			if tt.method == http.MethodPut {
				req = chunkRequest(t, tt.server, path, 0, len(archive), archive)
			}

			res := send(t, fromOrigin(req, tt.origin))

			if got := accessControl(res.header); len(got) != 0 {
				t.Fatalf("CORS headers = %v, want none (status %d)", got, res.status)
			}
		})
	}
}

func TestServerStartsWithBareSecureUploadOrigins(t *testing.T) {
	for _, origins := range []string{"https://a.com:8443", "http://localhost:5173", " https://a.com , ,http://[::1]:8080 "} {
		t.Run(origins, func(t *testing.T) {
			cfg := testConfig
			cfg.UploadOrigins = origins

			if _, err := New(cfg); err != nil {
				t.Fatalf("New = %v, want nil", err)
			}
		})
	}
}

func TestServerRefusesUploadOriginsThatAreNotBareSecureOrigins(t *testing.T) {
	for _, origins := range []string{"*", "https://*.a.com", "https://a.com/path", "https://a.com/", "https://a.com?x=1", "https://user@a.com", "http://example.com", "https://a.com,http://example.com", "https://App.example.com", "https://a.com:443", "http://localhost:80"} {
		t.Run(origins, func(t *testing.T) {
			cfg := testConfig
			cfg.UploadOrigins = origins

			_, err := New(cfg)

			if err == nil || !strings.Contains(err.Error(), "API_UPLOAD_ORIGINS") {
				t.Fatalf("New = %v, want an error naming API_UPLOAD_ORIGINS", err)
			}
		})
	}
}
