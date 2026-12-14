package api

import (
	"net/http"
	"testing"

	"github.com/neblens/kourou/core/domain/organization"
)

func perHour(requests int) *organization.Rate {
	return &organization.Rate{Requests: requests, PeriodSeconds: 3600}
}

func readModels(t *testing.T, server string, key string) response {
	t.Helper()
	return call(t, http.MethodGet, server+"/v1/models", key, nil)
}

func TestAnOrganizationsReadBudgetIsSharedByItsServiceAccounts(t *testing.T) {
	server := limitedServer(t, RateLimits{Read: "2/h"}, "")
	org := newTenant(t)
	patchOrganization(t, org, organization.Patch{RateLimits: map[string]*organization.Rate{"read": perHour(2)}})
	_, otherKey := newKey(t, org.id, "other")
	wantStatus(t, readModels(t, server.URL, org.key), http.StatusOK)
	wantStatus(t, readModels(t, server.URL, otherKey), http.StatusOK)

	res := readModels(t, server.URL, org.key)

	wantRateLimited(t, res)
}

func TestAnotherOrganizationReadsWhileOneIsOverItsBudget(t *testing.T) {
	server := limitedServer(t, RateLimits{}, "")
	spender := newTenant(t)
	patchOrganization(t, spender, organization.Patch{RateLimits: map[string]*organization.Rate{"read": perHour(1)}})
	wantStatus(t, readModels(t, server.URL, spender.key), http.StatusOK)
	wantRateLimited(t, readModels(t, server.URL, spender.key))
	other := newTenant(t)
	patchOrganization(t, other, organization.Patch{RateLimits: map[string]*organization.Rate{"read": perHour(1)}})

	res := readModels(t, server.URL, other.key)

	wantStatus(t, res, http.StatusOK)
}

func TestExhaustingAnOrganizationsWriteBudgetLeavesItsReadsOpen(t *testing.T) {
	server := limitedServer(t, RateLimits{}, "")
	org := newTenant(t)
	patchOrganization(t, org, organization.Patch{RateLimits: map[string]*organization.Rate{"write": perHour(1), "read": perHour(1)}})
	newModel(t, server, org.key, uniqueName())
	wantRateLimited(t, call(t, http.MethodPost, server.URL+"/v1/models", org.key, map[string]any{"name": uniqueName(), "builds": everyBuild()}))

	res := readModels(t, server.URL, org.key)

	wantStatus(t, res, http.StatusOK)
}

func TestAnAccountOverItsOwnBudgetIsRefusedWhileItsOrganizationHasHeadroom(t *testing.T) {
	server := limitedServer(t, RateLimits{Read: "1/h"}, "")
	org := newTenant(t)
	patchOrganization(t, org, organization.Patch{RateLimits: map[string]*organization.Rate{"read": perHour(100)}})
	wantStatus(t, readModels(t, server.URL, org.key), http.StatusOK)

	res := readModels(t, server.URL, org.key)

	wantRateLimited(t, res)
}

func TestAChangedOrganizationBudgetAppliesFromTheNextRequest(t *testing.T) {
	tests := []struct {
		name string
		rate *organization.Rate
	}{
		{"set off", nil},
		{"raised", perHour(3)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := limitedServer(t, RateLimits{}, "")
			org := newTenant(t)
			patchOrganization(t, org, organization.Patch{RateLimits: map[string]*organization.Rate{"read": perHour(1)}})
			wantStatus(t, readModels(t, server.URL, org.key), http.StatusOK)
			wantRateLimited(t, readModels(t, server.URL, org.key))
			patchOrganization(t, org, organization.Patch{RateLimits: map[string]*organization.Rate{"read": tt.rate}})

			res := readModels(t, server.URL, org.key)

			wantStatus(t, res, http.StatusOK)
		})
	}
}

func TestUploadLinksOfOneOrganizationShareItsChunkBudget(t *testing.T) {
	server := limitedServer(t, RateLimits{}, "")
	org := newTenant(t)
	patchOrganization(t, org, organization.Patch{RateLimits: map[string]*organization.Rate{"chunk": perHour(1)}})
	_, otherKey := newKey(t, org.id, "other")
	tg := newTarget(t, server, org)
	archive := newArchive()
	tg.upload(t, server, org.key, archive)

	res := put(t, server, tg.start(t, otherKey, archive).URL, archive)

	wantRateLimited(t, res)
}
