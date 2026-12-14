package devices

import (
	"fmt"
	"net/http"
	"net/netip"

	"github.com/neblens/kourou/server/common/web"
)

type limits struct {
	trustedProxies []netip.Prefix
	ip             web.Tier
	ips            *web.Limiter
}

func newLimits(cfg Config) (limits, error) {
	trusted, err := web.ParsePrefixes(cfg.TrustedProxies)
	if err != nil {
		return limits{}, fmt.Errorf("DEVICES_TRUSTED_PROXIES: %w", err)
	}
	ip, err := web.ParseTier("ip", "DEVICES_RATE_LIMIT_IP", cfg.RateLimitIP, "1200/m")
	if err != nil {
		return limits{}, err
	}
	return limits{trustedProxies: trusted, ip: ip, ips: web.NewLimiter()}, nil
}

func (l limits) byIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if l.ips.Refuse(w, r, web.Budget{Tier: l.ip, ID: web.ClientIP(r, l.trustedProxies).String()}) {
			return
		}
		next.ServeHTTP(w, r)
	})
}
