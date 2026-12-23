package api

import (
	"net/http"
	"testing"

	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/server/common/driver/postgres"
)

func TestABudgetSpentOnOneReplicaIsRefusedOnTheOther(t *testing.T) {
	tests := []struct {
		name         string
		account      RateLimits
		organization map[string]*organization.Rate
	}{
		{"account", RateLimits{Read: "1/h"}, nil},
		{"organization", RateLimits{}, map[string]*organization.Rate{"read": perHour(1)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first, second := limitedServer(t, tt.account, ""), limitedServer(t, tt.account, "")
			org := newTenant(t)
			patchOrganization(t, org, organization.Patch{RateLimits: tt.organization})
			wantStatus(t, readModels(t, first.URL, org.key), http.StatusOK)

			res := readModels(t, second.URL, org.key)

			wantRateLimited(t, res)
		})
	}
}

func TestAChunkBudgetSpentOnOneReplicaIsRefusedOnTheOther(t *testing.T) {
	limits := RateLimits{Chunk: "1/h"}
	first, second := limitedServer(t, limits, ""), limitedServer(t, limits, "")
	org := newTenant(t)
	tg := newTarget(t, first, org)
	archive := newArchive()
	tg.upload(t, first, org.key, archive)

	res := put(t, second, tg.start(t, org.key, archive).URL, archive)

	wantRateLimited(t, res)
}

func TestAnAddressRefusedOnOneReplicaSpendsNoSharedBudgetAndPassesOnTheOther(t *testing.T) {
	limits := RateLimits{IP: "1/h", Read: "2/h"}
	first, second := limitedServer(t, limits, ""), limitedServer(t, limits, "")
	owner := newTenant(t)
	wantStatus(t, readModels(t, first.URL, owner.key), http.StatusOK)
	wantRateLimited(t, readModels(t, first.URL, owner.key))

	res := readModels(t, second.URL, owner.key)

	wantStatus(t, res, http.StatusOK)
}

func TestOnlyACountedRequestFailsWhileBudgetsCannotBeCounted(t *testing.T) {
	unreachable, err := postgres.Open(t.Context(), testDatabaseURL, postgres.APIRole)
	if err != nil {
		t.Fatal(err)
	}
	unreachable.Close()
	tests := []struct {
		name string
		read string
		want int
	}{
		{"counted", "1/h", http.StatusInternalServerError},
		{"off", "off", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testConfig
			cfg.RateLimits.Read = tt.read
			cfg.Budgets = unreachable.RateBudgets()

			res := readModels(t, newServerWith(t, cfg).URL, newTenant(t).key)

			wantStatus(t, res, tt.want)
		})
	}
}

func TestAnAccountWhoseRateChangedStartsFull(t *testing.T) {
	owner := newTenant(t)
	before := limitedServer(t, RateLimits{Read: "1/h"}, "")
	wantStatus(t, readModels(t, before.URL, owner.key), http.StatusOK)
	wantRateLimited(t, readModels(t, before.URL, owner.key))

	res := readModels(t, limitedServer(t, RateLimits{Read: "2/h"}, "").URL, owner.key)

	wantStatus(t, res, http.StatusOK)
}
