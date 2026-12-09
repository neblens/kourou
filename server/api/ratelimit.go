package api

import (
	"fmt"
	"net/http"
	"net/netip"

	"github.com/neblens/kourou/server/common/web"
)

type limits struct {
	trustedProxies                  []netip.Prefix
	ip, read, write, transfer, link web.Tier
	ips, endpoints                  *web.Limiter
}

func newLimits(cfg Config) (limits, error) {
	trusted, err := web.ParseTrustedProxies(cfg.TrustedProxies)
	if err != nil {
		return limits{}, fmt.Errorf("TRUSTED_PROXIES: %w", err)
	}
	l := limits{trustedProxies: trusted, ips: web.NewLimiter(), endpoints: web.NewLimiter()}
	for _, t := range []struct {
		tier                           *web.Tier
		name, setting, value, fallback string
	}{
		{&l.ip, "ip", "RATE_LIMIT_IP", cfg.RateLimits.IP, "1200/m"},
		{&l.read, "read", "RATE_LIMIT_READ", cfg.RateLimits.Read, "600/m"},
		{&l.write, "write", "RATE_LIMIT_WRITE", cfg.RateLimits.Write, "120/m"},
		{&l.transfer, "transfer", "RATE_LIMIT_TRANSFER", cfg.RateLimits.Transfer, "60/m"},
		{&l.link, "link", "RATE_LIMIT_LINK", cfg.RateLimits.Link, "300/m"},
	} {
		rate, err := web.ParseRateSetting(t.setting, t.value, t.fallback)
		if err != nil {
			return limits{}, err
		}
		*t.tier = web.Tier{Name: t.name, Rate: rate}
	}
	return l, nil
}

func (l limits) byIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" && l.ips.Refuse(w, r, l.ip, web.ClientIP(r, l.trustedProxies).String()) {
			return
		}
		next.ServeHTTP(w, r)
	})
}
