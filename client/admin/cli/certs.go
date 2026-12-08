package cli

import (
	"context"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

const (
	caName     = "kourou-admin-ca"
	validity   = 3650 * 24 * time.Hour
	caCert     = "ca.pem"
	caKey      = "ca.key"
	serverCert = "admin-server.pem"
	serverKey  = "admin-server.key"
)

type newFile struct {
	path    string
	data    []byte
	private bool
}

type issuer struct {
	cert *x509.Certificate
	key  *mldsa.PrivateKey
	pem  []byte
}

func issueCA(_ context.Context, _ session, args []string) error {
	dir := args[0]
	certFile, keyFile := filepath.Join(dir, caCert), filepath.Join(dir, caKey)
	if err := refuseExisting(certFile, keyFile); err != nil {
		return err
	}
	key, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return fmt.Errorf("generate the CA key: %w", err)
	}
	template := &x509.Certificate{
		Subject:               pkix.Name{CommonName: caName},
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	cert, err := sign(template, template, key.Public(), key)
	if err != nil {
		return err
	}
	keyPEM, err := privateKeyPEM(key)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writeAllNew(newFile{keyFile, keyPEM, true}, newFile{certFile, cert, false})
}

func issueServer(_ context.Context, _ session, args []string) error {
	caDir, dnsNames := args[0], args[1:]
	certFile, keyFile := filepath.Join(caDir, serverCert), filepath.Join(caDir, serverKey)
	if err := refuseExisting(certFile, keyFile); err != nil {
		return err
	}
	ca, err := loadIssuer(caDir)
	if err != nil {
		return err
	}
	cert, key, err := ca.issueLeaf(&x509.Certificate{
		Subject:     pkix.Name{CommonName: dnsNames[0]},
		DNSNames:    dnsNames,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	if err != nil {
		return err
	}
	return writeAllNew(newFile{keyFile, key, true}, newFile{certFile, cert, false})
}

func issueProfile(_ context.Context, s session, args []string) error {
	caDir, name, url := args[0], args[1], args[2]
	if err := profileName(name); err != nil {
		return err
	}
	home, err := profilesHome(s.home)
	if err != nil {
		return err
	}
	dir := filepath.Join(home, name)
	if err := refuseExisting(dir); err != nil {
		return err
	}
	ca, err := loadIssuer(caDir)
	if err != nil {
		return err
	}
	cert, key, err := ca.issueLeaf(&x509.Certificate{
		Subject:     pkix.Name{CommonName: name},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return err
	}
	err = writeAllNew(
		newFile{filepath.Join(dir, "url"), []byte(url + "\n"), false},
		newFile{filepath.Join(dir, "client.key"), key, true},
		newFile{filepath.Join(dir, "client.pem"), cert, false},
		newFile{filepath.Join(dir, "ca.pem"), ca.pem, false},
	)
	if err != nil {
		return errors.Join(err, os.Remove(dir))
	}
	return nil
}

// shortcut: the CA key must sit on the machine issuing a profile, and there is no renewal or revocation yet, see the Admin certificates card.
func loadIssuer(caDir string) (issuer, error) {
	keyFile, certFile := filepath.Join(caDir, caKey), filepath.Join(caDir, caCert)
	keyPEM, err := os.ReadFile(keyFile)
	if err != nil {
		return issuer{}, err
	}
	key, ok := parseKey(keyPEM)
	if !ok {
		return issuer{}, fmt.Errorf("%s holds no ML-DSA key", keyFile)
	}
	certPEM, err := os.ReadFile(certFile)
	if err != nil {
		return issuer{}, err
	}
	cert, ok := parseCA(certPEM)
	if !ok {
		return issuer{}, fmt.Errorf("%s holds no CA certificate", certFile)
	}
	return issuer{cert: cert, key: key, pem: certPEM}, nil
}

func parseKey(data []byte) (*mldsa.PrivateKey, bool) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, false
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, false
	}
	mldsaKey, ok := key.(*mldsa.PrivateKey)
	return mldsaKey, ok
}

func parseCA(data []byte) (*x509.Certificate, bool) {
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil || !cert.IsCA {
		return nil, false
	}
	return cert, true
}

func (ca issuer) issueLeaf(template *x509.Certificate) (cert, key []byte, err error) {
	leafKey, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return nil, nil, fmt.Errorf("generate the %s key: %w", template.Subject.CommonName, err)
	}
	template.KeyUsage = x509.KeyUsageDigitalSignature
	template.BasicConstraintsValid = true
	if cert, err = sign(template, ca.cert, leafKey.Public(), ca.key); err != nil {
		return nil, nil, err
	}
	key, err = privateKeyPEM(leafKey)
	return cert, key, err
}

func sign(template, parent *x509.Certificate, public any, signer *mldsa.PrivateKey) ([]byte, error) {
	template.NotBefore = time.Now()
	template.NotAfter = template.NotBefore.Add(validity)
	der, err := x509.CreateCertificate(rand.Reader, template, parent, public, signer)
	if err != nil {
		return nil, fmt.Errorf("issue the %s certificate: %w", template.Subject.CommonName, err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), nil
}

func privateKeyPEM(key *mldsa.PrivateKey) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, fmt.Errorf("encode the key: %w", err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

func refuseExisting(paths ...string) error {
	for _, path := range paths {
		_, err := os.Lstat(path)
		if err == nil {
			return fmt.Errorf("%s already exists, refusing to overwrite it", path)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func writeAllNew(files ...newFile) error {
	for i, f := range files {
		if err := writeNew(f); err != nil {
			for _, written := range files[:i] {
				err = errors.Join(err, os.Remove(written.path))
			}
			return err
		}
	}
	return nil
}

func writeNew(f newFile) error {
	mode := fs.FileMode(0o644)
	if f.private {
		mode = 0o600
	}
	file, err := os.OpenFile(f.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = file.Write(f.data)
	if err = errors.Join(err, file.Close()); err != nil {
		return errors.Join(err, os.Remove(f.path))
	}
	return nil
}
