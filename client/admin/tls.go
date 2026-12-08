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
		return nil, fmt.Errorf("load client certificate %s and key %s: %w", cfg.CertFile, cfg.KeyFile, err)
	}
	bundle, err := os.ReadFile(cfg.CAFile)
	if err != nil {
		return nil, fmt.Errorf("read CA file: %w", err)
	}
	tlsCfg, roots, err := pqtls.Config(cert, cfg.CertFile, bundle, cfg.CAFile)
	if err != nil {
		return nil, err
	}
	tlsCfg.RootCAs = roots
	return tlsCfg, nil
}
