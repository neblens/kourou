package cli

import (
	"context"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/neblens/kourou/client/admin"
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
	cert, key, err := issue(&x509.Certificate{
		Subject:               pkix.Name{CommonName: caName},
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}, nil)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return writeAllNew(newFile{keyFile, key, true}, newFile{certFile, cert, false})
}

func issueServer(_ context.Context, _ session, args []string) error {
	caDir, hosts := args[0], args[1:]
	certFile, keyFile := filepath.Join(caDir, serverCert), filepath.Join(caDir, serverKey)
	if err := refuseExisting(certFile, keyFile); err != nil {
		return err
	}
	ca, err := loadIssuer(caDir)
	if err != nil {
		return err
	}
	cert, key, err := issue(leafTemplate(hosts[0], x509.ExtKeyUsageServerAuth, hosts...), &ca)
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
	if _, err := admin.BaseURL(url); err != nil {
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
	cert, key, err := issue(leafTemplate(name, x509.ExtKeyUsageClientAuth), &ca)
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
		newFile{filepath.Join(dir, profileURL), []byte(url + "\n"), false},
		newFile{filepath.Join(dir, clientKey), key, true},
		newFile{filepath.Join(dir, clientCert), cert, false},
		newFile{filepath.Join(dir, caCert), ca.pem, false},
	)
	if err != nil {
		return errors.Join(err, os.Remove(dir))
	}
	return nil
}

// shortcut: the CA key must sit on the machine issuing a profile, and there is no renewal or revocation yet, see the Admin certificates card.
func loadIssuer(caDir string) (issuer, error) {
	certFile := filepath.Join(caDir, caCert)
	pair, err := tls.LoadX509KeyPair(certFile, filepath.Join(caDir, caKey))
	if err != nil {
		return issuer{}, fmt.Errorf("load the CA from %s: %w", caDir, err)
	}
	key, ok := pair.PrivateKey.(*mldsa.PrivateKey)
	if !ok {
		return issuer{}, fmt.Errorf("%s holds no ML-DSA key", filepath.Join(caDir, caKey))
	}
	if !pair.Leaf.IsCA {
		return issuer{}, fmt.Errorf("%s holds no CA certificate", certFile)
	}
	var chain []byte
	for _, der := range pair.Certificate {
		chain = append(chain, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	return issuer{cert: pair.Leaf, key: key, pem: chain}, nil
}

func leafTemplate(commonName string, usage x509.ExtKeyUsage, hosts ...string) *x509.Certificate {
	template := &x509.Certificate{
		Subject:               pkix.Name{CommonName: commonName},
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{usage},
	}
	for _, host := range hosts {
		if ip := net.ParseIP(host); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else {
			template.DNSNames = append(template.DNSNames, host)
		}
	}
	return template
}

func issue(template *x509.Certificate, parent *issuer) (cert, key []byte, err error) {
	name := template.Subject.CommonName
	newKey, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return nil, nil, fmt.Errorf("generate the %s key: %w", name, err)
	}
	parentCert, signer := template, newKey
	if parent != nil {
		parentCert, signer = parent.cert, parent.key
	}
	template.NotBefore = time.Now()
	template.NotAfter = template.NotBefore.Add(validity)
	der, err := x509.CreateCertificate(rand.Reader, template, parentCert, newKey.Public(), signer)
	if err != nil {
		return nil, nil, fmt.Errorf("issue the %s certificate: %w", name, err)
	}
	key, err = privateKeyPEM(newKey)
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), key, err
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
