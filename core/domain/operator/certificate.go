package operator

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"slices"
	"strings"
	"time"
)

func Fingerprint(der []byte) string {
	sum := sha256.Sum256(der)
	return hex.EncodeToString(sum[:])
}

func ValidFingerprint(s string) bool {
	return len(s) == 2*sha256.Size && strings.Trim(s, "0123456789abcdef") == ""
}

func CheckCertificate(pemBytes []byte, pool *x509.CertPool, now time.Time) (name, fingerprint string, err error) {
	block, rest := pem.Decode(pemBytes)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) > 0 {
		return "", "", fmt.Errorf("%w: expected exactly one PEM certificate", ErrInvalidCertificate)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", "", fmt.Errorf("%w: unreadable certificate", ErrInvalidCertificate)
	}
	if cert.PublicKeyAlgorithm != x509.MLDSA {
		return "", "", fmt.Errorf("%w: it carries no ML-DSA key", ErrInvalidCertificate)
	}
	if !slices.Contains(cert.ExtKeyUsage, x509.ExtKeyUsageClientAuth) {
		return "", "", fmt.Errorf("%w: it is not a client certificate", ErrInvalidCertificate)
	}
	if _, err := cert.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, CurrentTime: now}); err != nil {
		return "", "", fmt.Errorf("%w: it is expired or not issued by the admin CA", ErrInvalidCertificate)
	}
	if err := ValidName(cert.Subject.CommonName); err != nil {
		return "", "", fmt.Errorf("common name %q: %w", cert.Subject.CommonName, err)
	}
	return cert.Subject.CommonName, Fingerprint(cert.Raw), nil
}
