package admin

import (
	"crypto/tls"
	"fmt"
	"os"
	"time"

	"github.com/neblens/kourou/core/pqtls"
)

const serverSource = "the admin server certificate"

func tlsConfig(cfg Config) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("load client certificate %s and key %s: %w", cfg.CertFile, cfg.KeyFile, err)
	}
	warn := cfg.Warn
	if warn == nil {
		warn = func(string) {}
	}
	warning, err := pqtls.Expiry(cfg.CertFile, cert.Leaf, time.Now())
	if err != nil {
		return nil, err
	}
	if warning != "" {
		warn(warning)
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
	verifyChain := tlsCfg.VerifyConnection
	tlsCfg.VerifyConnection = func(state tls.ConnectionState) error {
		if err := verifyChain(state); err != nil {
			return err
		}
		warning, err := pqtls.Expiry(serverSource, state.PeerCertificates[0], time.Now())
		if warning != "" {
			warn(warning)
		}
		return err
	}
	return tlsCfg, nil
}
