package cmd_test

import (
	"crypto/mldsa"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func readPEM(t *testing.T, path, kind string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != kind {
		t.Fatalf("%s holds no %s block", path, kind)
	}
	return block.Bytes
}

func verifyLinkKeys(t *testing.T, dir string) {
	t.Helper()
	private, err := x509.ParsePKCS8PrivateKey(readPEM(t, filepath.Join(dir, "link-signing.key"), "PRIVATE KEY"))
	if err != nil {
		t.Fatal(err)
	}
	public, err := x509.ParsePKIXPublicKey(readPEM(t, filepath.Join(dir, "link-signing.pub"), "PUBLIC KEY"))
	if err != nil {
		t.Fatal(err)
	}
	key, ok := private.(*mldsa.PrivateKey)
	signature, signErr := key.Sign(nil, []byte("link"), nil)
	pub, _ := public.(*mldsa.PublicKey)
	if !ok || signErr != nil || pub == nil || pub.Parameters() != mldsa.MLDSA44() || mldsa.Verify(pub, []byte("link"), signature, nil) != nil {
		t.Fatalf("keys = %T and %T, want an ML-DSA-44 pair whose public key verifies the private one", private, public)
	}
}

func TestLinkKeysWritesAnMLDSA44PairWhosePublicKeyVerifiesThePrivateOne(t *testing.T) {
	in := newInstall(t)

	if err := in.certs(t, "link-keys", in.caDir); err != nil {
		t.Fatal(err)
	}

	verifyLinkKeys(t, in.caDir)
	if info, err := os.Stat(filepath.Join(in.caDir, "link-signing.key")); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("signing key: stat = %v, %v, want mode 0600", info, err)
	}
}

func TestLinkKeysRefusesToOverwriteAnExistingPair(t *testing.T) {
	in := newInstall(t)
	if err := in.certs(t, "link-keys", in.caDir); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, in.caDir)

	err := in.certs(t, "link-keys", in.caDir)

	want := filepath.Join(in.caDir, "link-signing.key") + " already exists, refusing to overwrite it"
	if err == nil || err.Error() != want || !reflect.DeepEqual(snapshot(t, in.caDir), before) {
		t.Fatalf("error = %v, want %q and the pair untouched", err, want)
	}
}
