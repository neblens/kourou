package api

import (
	"context"
	"fmt"
	"net/http"
	"net/netip"

	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/server/common/web"
)

type limits struct {
	trustedProxies                         []netip.Prefix
	ip, read, write, transfer, link, chunk web.Tier
	ips                                    *web.Limiter
}

func newLimits(cfg Config) (limits, error) {
	trusted, err := web.ParsePrefixes(cfg.TrustedProxies)
	if err != nil {
		return limits{}, fmt.Errorf("API_TRUSTED_PROXIES: %w", err)
	}
	l := limits{trustedProxies: trusted, ips: web.NewLimiter()}
	for _, t := range []struct {
		tier                           *web.Tier
		name, setting, value, fallback string
	}{
		{&l.ip, "ip", "API_RATE_LIMIT_IP", cfg.RateLimits.IP, "1200/m"},
		{&l.read, "read", "API_RATE_LIMIT_READ", cfg.RateLimits.Read, "600/m"},
		{&l.write, "write", "API_RATE_LIMIT_WRITE", cfg.RateLimits.Write, "120/m"},
		{&l.transfer, "transfer", "API_RATE_LIMIT_TRANSFER", cfg.RateLimits.Transfer, "60/m"},
		{&l.link, "link", "API_RATE_LIMIT_LINK", cfg.RateLimits.Link, "300/m"},
		{&l.chunk, "chunk", "API_RATE_LIMIT_CHUNK", cfg.RateLimits.Chunk, "240/m"},
	} {
		if *t.tier, err = web.ParseTier(t.name, t.setting, t.value, t.fallback); err != nil {
			return limits{}, err
		}
	}
	return l, nil
}

func budgets(tier web.Tier, serviceAccountID, organizationID string, rates map[string]organization.Rate) []organization.Budget {
	var budgets []organization.Budget
	if tier.Rate != nil {
		budgets = append(budgets, budget("account", tier.Name, *tier.Rate, serviceAccountID))
	}
	if rate, ok := rates[tier.Name]; ok {
		budgets = append(budgets, budget("organization", tier.Name, rate, organizationID))
	}
	return budgets
}

func budget(scope, tier string, rate organization.Rate, id string) organization.Budget {
	return organization.Budget{Name: scope + ":" + tier + ":" + rate.String() + ":" + id, Rate: rate}
}

func (m routes) spend(ctx context.Context, budgets []organization.Budget) error {
	wait, err := m.Budgets.Spend(ctx, budgets)
	if err == nil && wait > 0 {
		return &web.RateLimitedError{Wait: wait}
	}
	return err
}

func (l limits) byIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if l.ips.Refuse(w, r, l.ip, web.ClientIP(r, l.trustedProxies).String()) {
			return
		}
		next.ServeHTTP(w, r)
	})
}
