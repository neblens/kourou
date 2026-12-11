package cmd

import (
	"cmp"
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
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/client/admin"
	"github.com/neblens/kourou/core/domain/operator"
)

const (
	caName     = "kourou-admin-ca"
	validity   = 3650 * 24 * time.Hour
	caCert     = "ca.pem"
	caKey      = "ca.key"
	serverCert = "admin-server.pem"
	serverKey  = "admin-server.key"
	shellSafe  = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-+=:,@%"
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

type issueFlags struct {
	out    string
	url    string
	noLink bool
}

func addOperatorCommand(s *session) *cobra.Command {
	command := leaf(s, "add <ca_dir> <name> [--out <dir>] [--no-link --url <url>]", "Issue an operator's client certificate, register it through the admin API with the current profile, then write it into a new profile of the home", addOperator, cmdline.ExactArgs("ca_dir", "name"))
	command.Flags().StringVar(&s.issue.url, "url", "", "With --no-link, the admin process URL the new profile reaches, otherwise the current profile's")
	command.Flags().StringVar(&s.issue.out, "out", "", "Write the new profile into this folder instead of the home, which stays untouched")
	command.Flags().BoolVar(&s.issue.noLink, "no-link", false, "Call no admin API and print the operators link command registering the certificate")
	command.PreRunE = func(cmd *cobra.Command, _ []string) error {
		for _, flag := range []string{"out", "url"} {
			if value, _ := cmd.Flags().GetString(flag); cmd.Flags().Changed(flag) && value == "" {
				return fmt.Errorf("--%s: empty", flag)
			}
		}
		switch linked := !s.issue.noLink; {
		case linked && s.issue.url != "":
			return errors.New("--url: only with --no-link, since a linked profile reaches the current profile's URL")
		case !linked && s.issue.url == "":
			return errors.New("--no-link: needs --url, the admin process URL the new profile reaches")
		}
		return nil
	}
	return command
}

func addOperator(ctx context.Context, s session, args []string) error {
	caDir, name := args[0], args[1]
	url, err := operatorURL(s)
	if err != nil {
		return err
	}
	target := cmp.Or(s.issue.out, s.home)
	home, err := checkNewProfile(target, name, url)
	if err != nil {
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
	if !s.issue.noLink {
		if err := register(ctx, s, cert); err != nil {
			return err
		}
	}
	if err := writeProfile(home, &ca, name, url, cert, key); err != nil {
		if !s.issue.noLink {
			return fmt.Errorf("%w; %s is registered, revoke it with: kouadm %s%soperators revoke %[2]s", err, name, homeFlag(s.home), profileFlag(s.profile))
		}
		return err
	}
	if s.issue.noLink {
		_, err = fmt.Fprintf(s.stderr, "Link it with: kouadm %soperators link %s\n", homeFlag(target), name)
	}
	return err
}

func operatorURL(s session) (string, error) {
	if s.issue.url != "" {
		return s.issue.url, nil
	}
	_, url, err := cmdline.OpenProfile(s.home, app, s.profile)
	return url, err
}

func register(ctx context.Context, s session, cert []byte) error {
	client, err := openProfile(s.home, s.profile)
	if err != nil {
		return err
	}
	_, err = client.RegisterOperator(ctx, cert)
	return err
}

func homeFlag(home string) string {
	if home == "" {
		return ""
	}
	if abs, err := filepath.Abs(home); err == nil {
		home = abs
	}
	return "--home " + shellWord(home) + " "
}

func profileFlag(profile string) string {
	if profile == "" {
		return ""
	}
	return "--profile " + shellWord(profile) + " "
}

func shellWord(word string) string {
	if word != "" && strings.Trim(word, shellSafe) == "" {
		return word
	}
	return "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
}

func checkNewProfile(home, name, url string) (string, error) {
	if err := operator.ValidName(name); err != nil {
		return "", fmt.Errorf("%w, not %q", err, name)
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
	return writeProfile(home, ca, name, url, cert, key)
}

func writeProfile(home string, ca *issuer, name, url string, cert, key []byte) error {
	return cmdline.AddProfile(home, app, name,
		cmdline.NewFile{Path: cmdline.ProfileURL, Data: []byte(url + "\n")},
		cmdline.NewFile{Path: clientKey, Data: key, Private: true},
		cmdline.NewFile{Path: clientCert, Data: cert},
		cmdline.NewFile{Path: caCert, Data: ca.pem},
	)
}

// shortcut: the CA key must sit on the machine issuing a profile, and there is no renewal yet, see the Admin certificates card.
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
