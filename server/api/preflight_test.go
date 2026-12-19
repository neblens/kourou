package api

import (
	"strings"
	"testing"

	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

func TestServerStartsWithTheLinkSigningKeyAndTheDevicesURL(t *testing.T) {
	for _, devicesURL := range []string{testDevicesURL, "https://devices.example.com/", "http://localhost:3101"} {
		t.Run(devicesURL, func(t *testing.T) {
			if _, err := New(Config{LinkSigningKeyFile: testConfig.LinkSigningKeyFile, DevicesURL: devicesURL, Logs: lognoop.NewLoggerProvider(), Traces: tracenoop.NewTracerProvider()}); err != nil {
				t.Fatalf("New = %v, want nil", err)
			}
		})
	}
}

func TestServerRefusesToStart(t *testing.T) {
	key := testConfig.LinkSigningKeyFile
	tests := []struct {
		name string
		cfg  Config
		want string
	}{
		{"no link signing key", Config{DevicesURL: testDevicesURL}, "API_LINK_SIGNING_KEY is not set"},
		{"link signing key missing", Config{LinkSigningKeyFile: t.TempDir() + "/missing.key", DevicesURL: testDevicesURL}, "API_LINK_SIGNING_KEY"},
		{"no devices URL", Config{LinkSigningKeyFile: key}, "API_DEVICES_URL is not set"},
		{"devices URL over plain http to a remote host", Config{LinkSigningKeyFile: key, DevicesURL: "http://devices.example.com"}, "API_DEVICES_URL"},
		{"devices URL with a query", Config{LinkSigningKeyFile: key, DevicesURL: "https://devices.example.com?x=1"}, "API_DEVICES_URL"},
		{"invalid API_DEFAULT_MAX_FILE_SIZE", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, MaxFileSize: "1MiB"}, "API_DEFAULT_MAX_FILE_SIZE"},
		{"zero API_RATE_LIMIT_IP", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, RateLimits: RateLimits{IP: "0/m"}}, "API_RATE_LIMIT_IP"},
		{"negative API_RATE_LIMIT_READ", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, RateLimits: RateLimits{Read: "-1/m"}}, "API_RATE_LIMIT_READ"},
		{"API_RATE_LIMIT_WRITE per day", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, RateLimits: RateLimits{Write: "5/d"}}, "API_RATE_LIMIT_WRITE"},
		{"API_RATE_LIMIT_TRANSFER not a rate", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, RateLimits: RateLimits{Transfer: "abc"}}, "API_RATE_LIMIT_TRANSFER"},
		{"API_RATE_LIMIT_LINK without a period", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, RateLimits: RateLimits{Link: "5"}}, "API_RATE_LIMIT_LINK"},
		{"API_RATE_LIMIT_LINK over zero minutes", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, RateLimits: RateLimits{Link: "5/0m"}}, "API_RATE_LIMIT_LINK"},
		{"API_RATE_LIMIT_IP finer than a nanosecond", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, RateLimits: RateLimits{IP: "2000000000/s"}}, "API_RATE_LIMIT_IP"},
		{"API_TRUSTED_PROXIES not an address", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, TrustedProxies: "10.0.0.0/8, proxy"}, "API_TRUSTED_PROXIES"},
		{"API_WEBHOOK_ALLOWED_CIDRS not a range", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, WebhookAllowedCIDRs: "127.0.0.0/8, internal"}, "API_WEBHOOK_ALLOWED_CIDRS"},
		{"API_WEBHOOK_HTTP_CIDRS not a range", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, WebhookHTTPCIDRs: "127.0.0.0/8, internal"}, "API_WEBHOOK_HTTP_CIDRS"},
		{"API_WEBHOOK_HTTP_CIDRS public address", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, WebhookHTTPCIDRs: "127.0.0.0/8, 93.184.215.14"}, "API_WEBHOOK_HTTP_CIDRS"},
		{"API_WEBHOOK_HTTP_CIDRS link-local cloud metadata", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, WebhookHTTPCIDRs: "169.254.169.254"}, "API_WEBHOOK_HTTP_CIDRS"},
		{"API_WEBHOOK_HTTP_CIDRS the whole internet", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, WebhookHTTPCIDRs: "0.0.0.0/0"}, "API_WEBHOOK_HTTP_CIDRS"},
		{"API_WEBHOOK_HTTP_CIDRS straddling a private range", Config{LinkSigningKeyFile: key, DevicesURL: testDevicesURL, WebhookHTTPCIDRs: "10.0.0.0/7"}, "API_WEBHOOK_HTTP_CIDRS"},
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
