package cmd

import (
	"bytes"
	"cmp"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/core/domain/operator"
)

func signCommand(s *session) *cobra.Command {
	command := leaf(s, "sign <ca_dir> <csr_file> [--days <n>]", "Sign an operator's certificate request and print the client certificate, registering nothing", issueSigned, cmdline.ExactArgs("ca_dir", "csr_file"))
	daysFlag(command, s)
	return command
}

func issueSigned(_ context.Context, s session, args []string) error {
	ca, err := loadIssuer(args[0])
	if err != nil {
		return err
	}
	cert, err := signRequestFile(&ca, args[1], "", s.issue.days)
	if err != nil {
		return err
	}
	_, err = s.stdout.Write(cert)
	return err
}

func addRequested(ctx context.Context, s session, caDir, name string) error {
	if err := operator.ValidName(name); err != nil {
		return fmt.Errorf("%w, not %q", err, name)
	}
	out := cmp.Or(s.issue.out, ".")
	if err := refuseExisting(filepath.Join(out, name)); err != nil {
		return err
	}
	ca, err := loadIssuer(caDir)
	if err != nil {
		return err
	}
	cert, err := signRequestFile(&ca, s.issue.csr, name, s.issue.days)
	if err != nil {
		return err
	}
	if err := register(ctx, s, cert); err != nil {
		return err
	}
	if err := cmdline.AddProfile(out, app, name, cmdline.NewFile{Path: clientCert, Data: cert}, cmdline.NewFile{Path: caCert, Data: ca.pem}); err != nil {
		return registeredError(err, s, name)
	}
	return nil
}

func signRequestFile(ca *issuer, path, wantName string, days int) ([]byte, error) {
	csrPEM, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cert, err := signRequest(ca, csrPEM, wantName, days)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return cert, nil
}

func signRequest(ca *issuer, csrPEM []byte, wantName string, days int) ([]byte, error) {
	block, rest := pem.Decode(csrPEM)
	if block == nil || block.Type != "CERTIFICATE REQUEST" || len(bytes.TrimSpace(rest)) > 0 {
		return nil, errors.New("expected exactly one PEM certificate request")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("unreadable certificate request: %w", err)
	}
	if csr.PublicKeyAlgorithm != x509.MLDSA {
		return nil, errors.New("the certificate request carries no ML-DSA key")
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, fmt.Errorf("the certificate request's signature: %w", err)
	}
	name := csr.Subject.CommonName
	if err := operator.ValidName(name); err != nil {
		return nil, fmt.Errorf("%w, not %q", err, name)
	}
	if wantName != "" && name != wantName {
		return nil, fmt.Errorf("the certificate request names %q, not %q", name, wantName)
	}
	return sign(leafTemplate(name, x509.ExtKeyUsageClientAuth), ca, csr.PublicKey, days)
}
