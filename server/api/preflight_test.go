package api

import (
	"strings"
	"testing"

	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

func TestServerStartsWithALongLinkKey(t *testing.T) {
	if _, err := New(Config{LinkKey: strings.Repeat("k", 32), Logs: lognoop.NewLoggerProvider(), Traces: tracenoop.NewTracerProvider()}); err != nil {
		t.Fatalf("New = %v, want nil", err)
	}
}

func TestServerRefusesToStart(t *testing.T) {
	linkKey := strings.Repeat("k", 32)
	tests := []struct {
		name string
		cfg  Config
		want string
	}{
		{"link key under 32 characters", Config{LinkKey: strings.Repeat("k", 31)}, "LINK_KEY"},
		{"invalid MAX_FILE_SIZE", Config{LinkKey: linkKey, MaxFileSize: "1MiB"}, "MAX_FILE_SIZE"},
		{"zero RATE_LIMIT_IP", Config{LinkKey: linkKey, RateLimits: RateLimits{IP: "0/m"}}, "RATE_LIMIT_IP"},
		{"negative RATE_LIMIT_READ", Config{LinkKey: linkKey, RateLimits: RateLimits{Read: "-1/m"}}, "RATE_LIMIT_READ"},
		{"RATE_LIMIT_WRITE per day", Config{LinkKey: linkKey, RateLimits: RateLimits{Write: "5/d"}}, "RATE_LIMIT_WRITE"},
		{"RATE_LIMIT_TRANSFER not a rate", Config{LinkKey: linkKey, RateLimits: RateLimits{Transfer: "abc"}}, "RATE_LIMIT_TRANSFER"},
		{"RATE_LIMIT_LINK without a period", Config{LinkKey: linkKey, RateLimits: RateLimits{Link: "5"}}, "RATE_LIMIT_LINK"},
		{"RATE_LIMIT_LINK over zero minutes", Config{LinkKey: linkKey, RateLimits: RateLimits{Link: "5/0m"}}, "RATE_LIMIT_LINK"},
		{"RATE_LIMIT_IP finer than a nanosecond", Config{LinkKey: linkKey, RateLimits: RateLimits{IP: "2000000000/s"}}, "RATE_LIMIT_IP"},
		{"TRUSTED_PROXIES not an address", Config{LinkKey: linkKey, TrustedProxies: "10.0.0.0/8, proxy"}, "TRUSTED_PROXIES"},
		{"WEBHOOK_ALLOWED_CIDRS not a range", Config{LinkKey: linkKey, WebhookAllowedCIDRs: "127.0.0.0/8, internal"}, "WEBHOOK_ALLOWED_CIDRS"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(tt.cfg)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("New = %v, want an error naming %s", err, tt.want)
			}
		})
	}
}
