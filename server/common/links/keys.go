package links

import (
	"crypto/mldsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"os"

	"github.com/neblens/kourou/core/domain/serviceaccount"
)

func LoadSigner(path string) (Signer, error) {
	der, err := readPEM(path, "PRIVATE KEY")
	if err != nil {
		return Signer{}, err
	}
	parsed, err := x509.ParsePKCS8PrivateKey(der)
	if err != nil {
		return Signer{}, fmt.Errorf("parse %s: %w", path, err)
	}
	key, ok := parsed.(*mldsa.PrivateKey)
	if !ok || key.PublicKey().Parameters() != mldsa.MLDSA44() {
		return Signer{}, fmt.Errorf("%s holds no ML-DSA-44 private key", path)
	}
	return Signer{key}, nil
}

func LoadVerifier(path string, accounts serviceaccount.ActiveChecker) (Verifier, error) {
	der, err := readPEM(path, "PUBLIC KEY")
	if err != nil {
		return Verifier{}, err
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return Verifier{}, fmt.Errorf("parse %s: %w", path, err)
	}
	key, ok := parsed.(*mldsa.PublicKey)
	if !ok || key.Parameters() != mldsa.MLDSA44() {
		return Verifier{}, fmt.Errorf("%s holds no ML-DSA-44 public key", path)
	}
	return Verifier{key, accounts}, nil
}

func readPEM(path, kind string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != kind {
		return nil, fmt.Errorf("%s holds no %s PEM block", path, kind)
	}
	return block.Bytes, nil
}
