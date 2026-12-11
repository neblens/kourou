package cmd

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

	"github.com/neblens/kourou/cli/internal/cmdline"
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

type issuer struct {
	cert *x509.Certificate
	key  *mldsa.PrivateKey
	pem  []byte
}

func issueCA(_ context.Context, _ session, args []string) error {
	return writeNewCA(args[0])
}

func writeNewCA(dir string) error {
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
	return cmdline.WriteAllNew(cmdline.NewFile{Path: keyFile, Data: key, Private: true}, cmdline.NewFile{Path: certFile, Data: cert})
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
	cert, key, err := serverCertificate(&ca, hosts)
	if err != nil {
		return err
	}
	return cmdline.WriteAllNew(cmdline.NewFile{Path: keyFile, Data: key, Private: true}, cmdline.NewFile{Path: certFile, Data: cert})
}

func serverCertificate(ca *issuer, hosts []string) (cert, key []byte, err error) {
	return issue(leafTemplate(hosts[0], x509.ExtKeyUsageServerAuth, hosts...), ca)
}

func issueProfile(_ context.Context, s session, args []string) error {
	caDir, name, url := args[0], args[1], args[2]
	home, err := checkNewProfile(s.home, name, url)
	if err != nil {
		return err
	}
	ca, err := loadIssuer(caDir)
	if err != nil {
		return err
	}
	return addProfile(home, &ca, name, url)
}

func checkNewProfile(home, name, url string) (string, error) {
	if err := cmdline.ProfileName(name); err != nil {
		return "", err
	}
	if _, err := admin.BaseURL(url); err != nil {
		return "", err
	}
	home, err := cmdline.ProfilesHome(home, app)
	if err != nil {
		return "", err
	}
	return home, refuseExisting(filepath.Join(home, name))
}

func addProfile(home string, ca *issuer, name, url string) error {
	cert, key, err := issue(leafTemplate(name, x509.ExtKeyUsageClientAuth), ca)
	if err != nil {
		return err
	}
	return cmdline.AddProfile(home, app, name,
		cmdline.NewFile{Path: cmdline.ProfileURL, Data: []byte(url + "\n")},
		cmdline.NewFile{Path: clientKey, Data: key, Private: true},
		cmdline.NewFile{Path: clientCert, Data: cert},
		cmdline.NewFile{Path: caCert, Data: ca.pem},
	)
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
