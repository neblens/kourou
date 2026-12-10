package devices

import (
	"strings"
	"testing"

	lognoop "go.opentelemetry.io/otel/log/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

func TestTheDevicesProcessStartsWithOnlyTheLinkPublicKey(t *testing.T) {
	if _, err := New(Config{LinkPublicKeyFile: testConfig.LinkPublicKeyFile, Logs: lognoop.NewLoggerProvider(), Traces: tracenoop.NewTracerProvider()}); err != nil {
		t.Fatalf("New = %v, want nil", err)
	}
}

func TestTheDevicesProcessRefusesToStart(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
		want string
	}{
		{"no link public key", Config{}, "DEVICES_LINK_PUBLIC_KEY is not set"},
		{"link public key missing", Config{LinkPublicKeyFile: t.TempDir() + "/missing.pub"}, "DEVICES_LINK_PUBLIC_KEY"},
		{"zero DEVICES_RATE_LIMIT_IP", Config{LinkPublicKeyFile: testConfig.LinkPublicKeyFile, RateLimitIP: "0/m"}, "DEVICES_RATE_LIMIT_IP"},
		{"DEVICES_TRUSTED_PROXIES not an address", Config{LinkPublicKeyFile: testConfig.LinkPublicKeyFile, TrustedProxies: "proxy"}, "DEVICES_TRUSTED_PROXIES"},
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
