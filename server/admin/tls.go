package admin

import (
	"crypto/tls"
	"fmt"
	"os"

	"github.com/neblens/kourou/core/pqtls"
)

func tlsConfig(cfg Config) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("load ADMIN_TLS_CERT and ADMIN_TLS_KEY: %w", err)
	}
	bundle, err := os.ReadFile(cfg.ClientCAFile)
	if err != nil {
		return nil, fmt.Errorf("read ADMIN_CLIENT_CA: %w", err)
	}
	tlsCfg, clientCAs, err := pqtls.Config(cert, "ADMIN_TLS_CERT", bundle, "ADMIN_CLIENT_CA")
	if err != nil {
		return nil, err
	}
	// shortcut: certificates are read at startup only and there is no CRL, so revoking one means removing it from ADMIN_CLIENT_CA (or rotating the CA) and restarting, add reloading or a CRL once operators rotate often.
	tlsCfg.ClientAuth = tls.RequireAndVerifyClientCert
	tlsCfg.ClientCAs = clientCAs
	return tlsCfg, nil
}
