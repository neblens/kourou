package links

import (
	"crypto/mldsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writePEM(t *testing.T, kind string, der []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "key.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeKeyPair(t *testing.T, params mldsa.Parameters) (private, public string) {
	t.Helper()
	key, err := mldsa.GenerateKey(params)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := x509.MarshalPKIXPublicKey(key.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	return writePEM(t, "PRIVATE KEY", der), writePEM(t, "PUBLIC KEY", pub)
}

func TestALinkSignedWithTheSigningKeyFileVerifiesWithThePublicKeyFile(t *testing.T) {
	private, public := writeKeyPair(t, mldsa.MLDSA44())
	signer, err := LoadSigner(private)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := LoadVerifier(public, activeAccounts{})
	if err != nil {
		t.Fatal(err)
	}
	link := sign(t, signer, newLink(Download))

	if _, err := verifier.Check(t.Context(), Download, link.file, link.query, time.Now()); err != nil {
		t.Fatalf("Verify = %v, want the link valid", err)
	}
}

func TestKeyFilesOtherThanMLDSA44AreRefused(t *testing.T) {
	private, public := writeKeyPair(t, mldsa.MLDSA65())
	if _, err := LoadSigner(private); err == nil {
		t.Fatal("LoadSigner accepted an ML-DSA-65 key, want refused")
	}
	if _, err := LoadVerifier(public, activeAccounts{}); err == nil {
		t.Fatal("LoadVerifier accepted an ML-DSA-65 key, want refused")
	}
}
