package pqtls

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"slices"
	"time"
)

func Config(cert tls.Certificate, certSource string, caBundle []byte, caSource string) (*tls.Config, *x509.CertPool, error) {
	if _, err := mldsaCertificates(certSource, cert.Certificate); err != nil {
		return nil, nil, err
	}
	pool, err := Pool(caSource, caBundle)
	if err != nil {
		return nil, nil, err
	}
	return &tls.Config{
		MinVersion:       tls.VersionTLS13,
		CurvePreferences: []tls.CurveID{tls.X25519MLKEM768, tls.SecP256r1MLKEM768, tls.SecP384r1MLKEM1024, tls.MLKEM1024},
		Certificates:     []tls.Certificate{cert},
		VerifyConnection: verifyChain,
	}, pool, nil
}

func mldsaCertificates(source string, ders [][]byte) ([]*x509.Certificate, error) {
	certs := make([]*x509.Certificate, 0, len(ders))
	for _, der := range ders {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, fmt.Errorf("parse %s: %w", source, err)
		}
		if cert.PublicKeyAlgorithm != x509.MLDSA {
			return nil, fmt.Errorf("%s holds %q, which carries no ML-DSA key", source, cert.Subject)
		}
		certs = append(certs, cert)
	}
	return certs, nil
}

func Pool(source string, bundle []byte) (*x509.CertPool, error) {
	var ders [][]byte
	for block, rest := pem.Decode(bundle); block != nil; block, rest = pem.Decode(rest) {
		ders = append(ders, block.Bytes)
	}
	if len(ders) == 0 {
		return nil, fmt.Errorf("%s holds no certificate", source)
	}
	certs, err := mldsaCertificates(source, ders)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	for _, cert := range certs {
		pool.AddCert(cert)
	}
	return pool, nil
}

const warnBefore = 30 * 24 * time.Hour

func Expiry(source string, cert *x509.Certificate, now time.Time) (string, error) {
	left := cert.NotAfter.Sub(now)
	if left > warnBefore {
		return "", nil
	}
	date := cert.NotAfter.UTC().Format(time.DateOnly)
	if left <= 0 {
		return "", fmt.Errorf("%s expired on %s", source, date)
	}
	const day = 24 * time.Hour
	return fmt.Sprintf("%s expires on %s, in %d days", source, date, (left+day-1)/day), nil
}

func verifyChain(state tls.ConnectionState) error {
	for _, chain := range state.VerifiedChains {
		if !slices.ContainsFunc(chain, func(cert *x509.Certificate) bool { return cert.PublicKeyAlgorithm != x509.MLDSA }) {
			return nil
		}
	}
	return errors.New("no verified peer certificate chain carries only ML-DSA keys")
}
