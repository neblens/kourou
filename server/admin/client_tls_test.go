package admin

import (
	"crypto/tls"
	"errors"
	"net/http"
	"strings"
	"testing"

	adminclient "github.com/neblens/kourou/client/admin"
)

func TestClientRefusesAClassicalServer(t *testing.T) {
	p := newPKI(t)
	dir := t.TempDir()
	classicalLeaf := p.ca.issueServer(t, ecdsaKey(t))
	classicalExchange, err := tlsConfig(p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	classicalExchange.CurvePreferences = []tls.CurveID{tls.X25519}
	cfg := adminclient.Config{
		CertFile: writeFile(t, dir, "client.pem", certBlock(p.client)),
		KeyFile:  writeFile(t, dir, "client.key", keyBlock(t, p.client)),
		CAFile:   p.cfg.ClientCAFile,
	}
	tests := []struct {
		name string
		tls  *tls.Config
	}{
		{"ECDSA leaf under the trusted ML-DSA CA", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{classicalLeaf.cert.Raw}, PrivateKey: classicalLeaf.key}}}},
		{"classical key exchange only", classicalExchange},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := startTLS(t, http.NotFoundHandler(), tt.tls)
			cfg.URL = server.URL
			client, err := adminclient.New(cfg)
			if err != nil {
				t.Fatal(err)
			}

			_, err = client.Organisations(t.Context())

			if _, answered := errors.AsType[*adminclient.Error](err); err == nil || answered || !strings.Contains(err.Error(), server.URL) {
				t.Fatalf("error = %v, want a refused handshake naming %s", err, server.URL)
			}
		})
	}
}
