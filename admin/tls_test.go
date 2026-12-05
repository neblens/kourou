package admin

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestHandshakeIsRefusedWithoutAPostQuantumTrustedClient(t *testing.T) {
	p := newPKI(t)
	server := startServer(t, p.cfg)
	untrusted := newCA(t, mldsaKey(t)).issueClient(t, mldsaKey(t))
	classical := p.ca.issueClient(t, ecdsaKey(t))
	tests := []struct {
		name string
		cfg  *tls.Config
	}{
		{"no client certificate", p.clientConfig(nil)},
		{"certificate from an untrusted ML-DSA CA", p.clientConfig(&untrusted)},
		{"ECDSA certificate signed by the trusted CA", p.clientConfig(&classical)},
		{"classical key exchange only", func() *tls.Config {
			cfg := p.clientConfig(&p.client)
			cfg.CurvePreferences = []tls.CurveID{tls.X25519}
			return cfg
		}()},
		{"TLS 1.2 at most", func() *tls.Config {
			cfg := p.clientConfig(&p.client)
			cfg.MaxVersion = tls.VersionTLS12
			return cfg
		}()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := get(server, tt.cfg); err == nil {
				t.Fatal("request succeeded, want a failed handshake")
			}
		})
	}
}

func TestAdminRefusesToStart(t *testing.T) {
	p := newPKI(t)
	dir := t.TempDir()
	classicalServer := p.ca.issueServer(t, ecdsaKey(t))
	classicalCA := newCA(t, ecdsaKey(t))
	missing := filepath.Join(dir, "missing.pem")
	tests := []struct {
		name   string
		change func(*Config)
	}{
		{"missing certificate file", func(c *Config) { c.CertFile = missing }},
		{"missing key file", func(c *Config) { c.KeyFile = missing }},
		{"missing CA file", func(c *Config) { c.ClientCAFile = missing }},
		{"ECDSA server certificate", func(c *Config) {
			c.CertFile = writeFile(t, dir, "ecdsa.pem", certBlock(classicalServer))
			c.KeyFile = writeFile(t, dir, "ecdsa.key", keyBlock(t, classicalServer))
		}},
		{"ECDSA certificate in the CA bundle", func(c *Config) {
			c.ClientCAFile = writeFile(t, dir, "mixed.pem", certBlock(p.ca), certBlock(classicalCA))
		}},
		{"empty CA bundle", func(c *Config) { c.ClientCAFile = writeFile(t, dir, "empty.pem") }},
		{"MAX_ARCHIVE_SIZE not a number", func(c *Config) { c.MaxArchiveSize = "1MiB" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := p.cfg
			tt.change(&cfg)

			if _, err := New(cfg); err == nil {
				t.Fatal("New = nil, want an error")
			}
		})
	}
}

func TestRequestWithoutAClientCertificateIsUnauthorized(t *testing.T) {
	admin, err := New(newPKI(t).cfg)
	if err != nil {
		t.Fatal(err)
	}
	res := httptest.NewRecorder()

	admin.server.Handler.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "/admin/organisations", nil))

	if res.Code != http.StatusUnauthorized || res.Body.Len() != 0 {
		t.Fatalf("answer = %d %q, want 401 with an empty body", res.Code, res.Body)
	}
}
