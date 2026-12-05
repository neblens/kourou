package admin

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"slices"
)

var postQuantumGroups = []tls.CurveID{tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.SecP384r1MLKEM1024, tls.MLKEM1024}

func tlsConfig(cfg Config) (*tls.Config, error) {
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("load ADMIN_TLS_CERT and ADMIN_TLS_KEY: %w", err)
	}
	if err := postQuantumServerChain(cert.Certificate); err != nil {
		return nil, err
	}
	clientCAs, err := clientCAPool(cfg.ClientCAFile)
	if err != nil {
		return nil, err
	}
	// shortcut: certificates are read at startup only and there is no CRL, so revoking one means removing it from ADMIN_CLIENT_CA (or rotating the CA) and restarting, add reloading or a CRL once operators rotate often.
	return &tls.Config{
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: postQuantumGroups,
		Certificates:     []tls.Certificate{cert},
		ClientAuth:       tls.RequireAndVerifyClientCert,
		ClientCAs:        clientCAs,
		VerifyConnection: verifyPostQuantumChain,
	}, nil
}

func clientCAPool(path string) (*x509.CertPool, error) {
	bundle, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read ADMIN_CLIENT_CA: %w", err)
	}
	pool := x509.NewCertPool()
	trusted := 0
	for block, rest := pem.Decode(bundle); block != nil; block, rest = pem.Decode(rest) {
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("parse ADMIN_CLIENT_CA: %w", err)
		}
		if cert.PublicKeyAlgorithm != x509.MLDSA {
			return nil, fmt.Errorf("ADMIN_CLIENT_CA holds %q, which carries no ML-DSA key", cert.Subject)
		}
		pool.AddCert(cert)
		trusted++
	}
	if trusted == 0 {
		return nil, errors.New("ADMIN_CLIENT_CA holds no certificate")
	}
	return pool, nil
}

func postQuantumServerChain(chain [][]byte) error {
	for _, der := range chain {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return fmt.Errorf("parse ADMIN_TLS_CERT: %w", err)
		}
		if cert.PublicKeyAlgorithm != x509.MLDSA {
			return fmt.Errorf("ADMIN_TLS_CERT holds %q, which carries no ML-DSA key", cert.Subject)
		}
	}
	return nil
}

func verifyPostQuantumChain(state tls.ConnectionState) error {
	for _, chain := range state.VerifiedChains {
		if !slices.ContainsFunc(chain, func(cert *x509.Certificate) bool { return cert.PublicKeyAlgorithm != x509.MLDSA }) {
			return nil
		}
	}
	return errors.New("no verified client certificate chain carries only ML-DSA keys")
}
