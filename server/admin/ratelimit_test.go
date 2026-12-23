package admin

import (
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

const bogusID = "00000000-0000-7000-8000-000000000000"

func (p pki) adminAs(t *testing.T, server string, client issued) testAdmin {
	t.Helper()
	c := &http.Client{Transport: &http.Transport{TLSClientConfig: p.clientConfig(&client)}}
	t.Cleanup(c.CloseIdleConnections)
	return testAdmin{url: server, client: c}
}

func limitedAdmin(t *testing.T, limits RateLimits) (pki, string) {
	t.Helper()
	p := newPKI(t)
	p.cfg.RateLimits = limits
	return p, startServer(t, p.cfg).URL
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

func TestAnotherCertificateKeepsItsOwnBudget(t *testing.T) {
	p, server := limitedAdmin(t, RateLimits{Read: "1/h"})
	spender := p.adminAs(t, server, p.client)
	wantStatus(t, spender.call(t, http.MethodGet, "/admin/organizations", nil), http.StatusOK)
	wantRateLimited(t, spender.call(t, http.MethodGet, "/admin/organizations", nil))

	other := p.ca.issueClient(t, mldsaKey(t))
	p.register(t, other)

	res := p.adminAs(t, server, other).call(t, http.MethodGet, "/admin/organizations", nil)

	wantStatus(t, res, http.StatusOK)
}

func TestEachAdminRouteCountsAgainstItsTier(t *testing.T) {
	org := "/admin/organizations/" + bogusID
	tests := []struct {
		name   string
		limits RateLimits
		method string
		path   string
	}{
		{"list organizations", RateLimits{Read: "1/h"}, http.MethodGet, "/admin/organizations"},
		{"list service accounts", RateLimits{Read: "1/h"}, http.MethodGet, org + "/service-accounts"},
		{"create an organization", RateLimits{Write: "1/h"}, http.MethodPost, "/admin/organizations"},
		{"patch an organization", RateLimits{Write: "1/h"}, http.MethodPatch, org},
		{"register a service account", RateLimits{Write: "1/h"}, http.MethodPost, org + "/service-accounts"},
		{"withdraw a service account", RateLimits{Write: "1/h"}, http.MethodDelete, org + "/service-accounts/" + bogusID},
		{"list operators", RateLimits{Read: "1/h"}, http.MethodGet, "/admin/operators"},
		{"register an operator", RateLimits{Write: "1/h"}, http.MethodPost, "/admin/operators"},
		{"revoke an operator", RateLimits{Write: "1/h"}, http.MethodDelete, "/admin/operators/ghost"},
		{"list locations", RateLimits{Read: "1/h"}, http.MethodGet, locationsPath},
		{"declare a location", RateLimits{Write: "1/h"}, http.MethodPost, locationsPath},
		{"replace a location's credentials", RateLimits{Write: "1/h"}, http.MethodPatch, locationsPath + "/ghost"},
		{"delete a location", RateLimits{Write: "1/h"}, http.MethodDelete, locationsPath + "/ghost"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, server := limitedAdmin(t, tt.limits)
			caller := p.adminAs(t, server, p.client)
			caller.call(t, tt.method, tt.path, nil)

			res := caller.call(t, tt.method, tt.path, nil)

			wantRateLimited(t, res)
		})
	}
}

func TestAnUnregisteredCertificateIsRateLimitedBeforeTheOperatorCheck(t *testing.T) {
	p, server := limitedAdmin(t, RateLimits{Read: "1/h"})
	stranger := p.adminAs(t, server, p.ca.issueClient(t, mldsaKey(t)))
	wantStatus(t, stranger.call(t, http.MethodGet, "/admin/organizations", nil), http.StatusUnauthorized)

	res := stranger.call(t, http.MethodGet, "/admin/organizations", nil)

	wantRateLimited(t, res)
}

func TestAdminRefusesAnInvalidRateLimit(t *testing.T) {
	tests := []struct {
		name   string
		limits RateLimits
		want   string
	}{
		{"zero ADMIN_RATE_LIMIT_READ", RateLimits{Read: "0/m"}, "ADMIN_RATE_LIMIT_READ"},
		{"ADMIN_RATE_LIMIT_WRITE per day", RateLimits{Write: "5/d"}, "ADMIN_RATE_LIMIT_WRITE"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := newPKI(t).cfg
			cfg.RateLimits = tt.limits

			_, err := New(cfg)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("New = %v, want an error naming %s", err, tt.want)
			}
		})
	}
}
