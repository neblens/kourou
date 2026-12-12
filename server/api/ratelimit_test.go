package api

import (
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/links"
)

const bogusID = "00000000-0000-7000-8000-000000000000"

func limitedServer(t *testing.T, limits RateLimits, trustedProxies string) *httptest.Server {
	t.Helper()
	cfg := testConfig
	cfg.RateLimits = limits
	cfg.TrustedProxies = trustedProxies
	return newServerWith(t, cfg)
}

func wantRateLimited(t *testing.T, res response) {
	t.Helper()
	wantStatus(t, res, http.StatusTooManyRequests)
	if got := decode[map[string]string](t, res); !reflect.DeepEqual(got, map[string]string{"error": "too many requests, retry later"}) {
		t.Fatalf("body = %v, want the rate limit error", got)
	}
	if seconds, err := strconv.Atoi(res.header.Get("Retry-After")); err != nil || seconds < 1 {
		t.Fatalf("Retry-After = %q, want a positive number of seconds", res.header.Get("Retry-After"))
	}
}

func TestRequestOverItsTierBudgetIsRefusedWithRetryAfter(t *testing.T) {
	server := limitedServer(t, RateLimits{Read: "2/h"}, "")
	owner := newTenant(t)
	wantStatus(t, call(t, http.MethodGet, server.URL+"/v1/models", owner.key, nil), http.StatusOK)
	wantStatus(t, call(t, http.MethodGet, server.URL+"/v1/models", owner.key, nil), http.StatusOK)

	res := call(t, http.MethodGet, server.URL+"/v1/models", owner.key, nil)

	wantRateLimited(t, res)
	if seconds, _ := strconv.Atoi(res.header.Get("Retry-After")); seconds > 1800 {
		t.Fatalf("Retry-After = %d, want at most the 1800 seconds one request takes to refill", seconds)
	}
}

func TestAnotherServiceAccountKeepsItsOwnBudget(t *testing.T) {
	server := limitedServer(t, RateLimits{Read: "1/h"}, "")
	spender := newTenant(t)
	wantStatus(t, call(t, http.MethodGet, server.URL+"/v1/models", spender.key, nil), http.StatusOK)
	wantRateLimited(t, call(t, http.MethodGet, server.URL+"/v1/models", spender.key, nil))

	res := call(t, http.MethodGet, server.URL+"/v1/models", newTenant(t).key, nil)

	wantStatus(t, res, http.StatusOK)
}

func TestExhaustingOneTierLeavesAnotherTierOpen(t *testing.T) {
	server := limitedServer(t, RateLimits{Read: "1/h"}, "")
	owner := newTenant(t)
	wantStatus(t, call(t, http.MethodGet, server.URL+"/v1/models", owner.key, nil), http.StatusOK)
	wantRateLimited(t, call(t, http.MethodGet, server.URL+"/v1/models", owner.key, nil))

	res := call(t, http.MethodPost, server.URL+"/v1/models", owner.key, map[string]any{"name": uniqueName(), "builds": everyBuild()})

	wantStatus(t, res, http.StatusCreated)
}

func TestEachRouteCountsAgainstItsTier(t *testing.T) {
	owner := newTenant(t)
	model := "/v1/models/" + bogusID
	version := model + "/versions/" + bogusID
	build := version + "/builds/" + bogusID
	tests := []struct {
		name   string
		limits RateLimits
		method string
		path   string
	}{
		{"upload status", RateLimits{Read: "1/h"}, http.MethodGet, build + "/upload"},
		{"delete a build", RateLimits{Write: "1/h"}, http.MethodDelete, build},
		{"start a build upload", RateLimits{Transfer: "1/h"}, http.MethodPost, version + "/builds"},
		{"create a download link", RateLimits{Link: "1/h"}, http.MethodPost, build + "/links"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := limitedServer(t, tt.limits, "")
			call(t, tt.method, server.URL+tt.path, owner.key, nil)

			res := call(t, tt.method, server.URL+tt.path, owner.key, nil)

			wantRateLimited(t, res)
		})
	}
}

func TestClientOverTheIPBudgetIsRefusedBeforeAuthentication(t *testing.T) {
	server := limitedServer(t, RateLimits{IP: "1/h"}, "")
	wantStatus(t, call(t, http.MethodGet, server.URL+"/v1/models", "", nil), http.StatusUnauthorized)

	res := call(t, http.MethodGet, server.URL+"/v1/models", "", nil)

	wantRateLimited(t, res)
}

func TestHealthCheckIsNeverLimited(t *testing.T) {
	server := limitedServer(t, RateLimits{IP: "1/h"}, "")
	for range 3 {
		wantStatus(t, call(t, http.MethodGet, server.URL+"/healthz", "", nil), http.StatusNoContent)
	}

	res := call(t, http.MethodGet, server.URL+"/v1/models", "", nil)

	wantStatus(t, res, http.StatusUnauthorized)
}

func TestIPBudgetIsSharedByOneClientAddress(t *testing.T) {
	const loopback = "127.0.0.1, ::1"
	tests := []struct {
		name           string
		trustedProxies string
		first, second  string
		want           int
	}{
		{"forwarded addresses from an untrusted peer are ignored", "", "203.0.113.1", "203.0.113.2", http.StatusTooManyRequests},
		{"a trusted proxy forwards distinct clients", loopback, "203.0.113.1", "203.0.113.2", http.StatusUnauthorized},
		{"a hop the client wrote before the proxy's is ignored", loopback, "198.51.100.1, 203.0.113.1", "198.51.100.2, 203.0.113.1", http.StatusTooManyRequests},
		{"trusted hops are skipped to reach the client", loopback + ", 192.0.2.0/24", "203.0.113.1, 192.0.2.7", "203.0.113.2, 192.0.2.7", http.StatusUnauthorized},
		{"IPv6 addresses in one /64 share a budget", loopback, "2001:db8:0:1::1", "2001:db8:0:1::2", http.StatusTooManyRequests},
		{"a malformed hop falls back to the proxy address, ignoring hops left of it", loopback, "203.0.113.1, garbage", "203.0.113.2, junk", http.StatusTooManyRequests},
		{"a trusted proxy appending ip:port keys on that IP", loopback, "9.9.9.9, 203.0.113.1:4711", "9.9.9.9, 203.0.113.2:4711", http.StatusUnauthorized},
		{"a trusted proxy writing a bracketed IPv6 hop keys on that IP", loopback, "[2001:db8:0:1::1]", "[2001:db8:0:2::1]", http.StatusUnauthorized},
		{"an IPv4-mapped CIDR trusts the IPv4 proxy", "::ffff:127.0.0.0/104", "203.0.113.1", "203.0.113.2", http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := limitedServer(t, RateLimits{IP: "1/h"}, tt.trustedProxies)
			first := request(t, http.MethodGet, server.URL+"/v1/models", "", nil)
			first.Header.Set("X-Forwarded-For", tt.first)
			wantStatus(t, send(t, first), http.StatusUnauthorized)
			second := request(t, http.MethodGet, server.URL+"/v1/models", "", nil)
			second.Header.Set("X-Forwarded-For", tt.second)

			res := send(t, second)

			wantStatus(t, res, tt.want)
		})
	}
}

func TestAServiceAccountOverItsChunkBudgetIsRefusedWhileAnotherOfItsOrganizationIsNot(t *testing.T) {
	server := limitedServer(t, RateLimits{Chunk: "1/h"}, "")
	org := newTenant(t)
	_, otherKey := newKey(t, org.id, "other")
	tg := newTarget(t, server, org)
	archive := newArchive()
	tg.upload(t, server, org.key, archive)
	wantRateLimited(t, put(t, server, tg.start(t, org.key, archive).URL, archive))

	res := put(t, server, tg.start(t, otherKey, archive).URL, archive)

	wantStatus(t, res, http.StatusCreated)
}

func TestAForgedLinkNamingAServiceAccountNeverSpendsItsChunkBudget(t *testing.T) {
	server := limitedServer(t, RateLimits{Chunk: "1/h"}, "")
	org := newTenant(t)
	tg := newTarget(t, server, org)
	archive := newArchive()
	upload := tg.start(t, org.key, archive)
	f := model.FileRef{ModelID: tg.modelID, VersionID: tg.versionID, BuildID: upload.ID}
	for _, forged := range []string{
		withParam(t, upload.URL, "signature", strings.Repeat("A", 3227)),
		signedFor(org, links.Upload, f, time.Now().Add(-time.Minute)),
	} {
		wantInvalidLink(t, put(t, server, forged, archive))
	}

	res := put(t, server, upload.URL, archive)

	wantStatus(t, res, http.StatusCreated)
}
