package admin

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/neblens/kourou/server/common/web"
)

type limits struct {
	read, write  web.Tier
	certificates *web.Limiter
}

func newLimits(cfg RateLimits) (limits, error) {
	read, err := web.ParseTier("read", "ADMIN_RATE_LIMIT_READ", cfg.Read, "300/m")
	if err != nil {
		return limits{}, err
	}
	write, err := web.ParseTier("write", "ADMIN_RATE_LIMIT_WRITE", cfg.Write, "60/m")
	if err != nil {
		return limits{}, err
	}
	return limits{read, write, web.NewLimiter()}, nil
}

func fingerprint(certificate []byte) string {
	sum := sha256.Sum256(certificate)
	return hex.EncodeToString(sum[:])
}
