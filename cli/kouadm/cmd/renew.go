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
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/neblens/kourou/cli/internal/cmdline"
	"github.com/neblens/kourou/client/admin"
)

const nextSuffix = ".next"

func requestCommand(s *session) *cobra.Command {
	command := leaf(s, "request <name> --url <url> [--out <dir>]", "Make a new profile holding the URL and a new key, and print the certificate request operators add --csr signs", requestOperator, cmdline.ExactArgs("name"))
	command.Flags().StringVar(&s.issue.url, "url", "", "The admin process URL the new profile reaches")
	command.Flags().StringVar(&s.issue.out, "out", "", "Write the new profile into this folder instead of the home")
	command.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if s.issue.url == "" {
			return errors.New("--url: needed, the admin process URL the new profile reaches")
		}
		return nonEmptyFlags(cmd, "out")
	}
	return command
}

func requestOperator(_ context.Context, s session, args []string) error {
	name, url := args[0], s.issue.url
	home, err := checkNewProfile(cmp.Or(s.issue.out, s.home), name, url)
	if err != nil {
		return err
	}
	key, csr, err := newRequest(name)
	if err != nil {
		return err
	}
	if err := cmdline.AddProfile(home, app, name, cmdline.NewFile{Path: cmdline.ProfileURL, Data: []byte(url + "\n")}, cmdline.NewFile{Path: clientKey, Data: key, Private: true}); err != nil {
		return err
	}
	_, err = s.stdout.Write(csr)
	return err
}

func newRequest(name string) (key, csr []byte, err error) {
	newKey, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		return nil, nil, fmt.Errorf("generate the %s key: %w", name, err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: name}}, newKey)
	if err != nil {
		return nil, nil, fmt.Errorf("make the %s certificate request: %w", name, err)
	}
	key, err = privateKeyPEM(newKey)
	return key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), err
}

func renewCommand(s *session) *cobra.Command {
	command := leaf(s, "renew <ca_dir> [--days <n>] | --request | --cert <file>", "Renew the current profile's certificate under the same name, at once with the CA, or with --request then, once certs sign answered, --cert", renewOperator, cobra.MatchAll(cobra.MaximumNArgs(1), cmdline.NonEmpty("ca_dir")))
	command.Flags().BoolVar(&s.issue.request, "request", false, "Write client.key.next into the profile and print its certificate request, for certs sign")
	command.Flags().StringVar(&s.issue.cert, "cert", "", "Swap in this certificate, which certs sign issued for client.key.next")
	daysFlag(command, s)
	command.PreRunE = func(cmd *cobra.Command, args []string) error {
		if err := nonEmptyFlags(cmd, "cert"); err != nil {
			return err
		}
		given := 0
		for _, set := range []bool{len(args) == 1, s.issue.request, s.issue.cert != ""} {
			if set {
				given++
			}
		}
		if given != 1 {
			return errors.New("renew takes exactly one of <ca_dir>, --request and --cert")
		}
		if len(args) == 0 && cmd.Flags().Changed("days") {
			return errors.New("--days: only with <ca_dir>, since certs sign sets the days of a requested certificate")
		}
		return nil
	}
	return command
}

func renewOperator(ctx context.Context, s session, args []string) error {
	dir, _, err := cmdline.OpenProfile(s.home, app, s.profile)
	if err != nil {
		return err
	}
	current, err := tls.LoadX509KeyPair(filepath.Join(dir, clientCert), filepath.Join(dir, clientKey))
	if err != nil {
		return fmt.Errorf("profile %q: %w", filepath.Base(dir), err)
	}
	name, keyNext := current.Leaf.Subject.CommonName, filepath.Join(dir, clientKey+nextSuffix)
	switch {
	case s.issue.request:
		key, csr, err := newRequest(name)
		if err != nil {
			return err
		}
		if err := cmdline.WriteAllNew(cmdline.NewFile{Path: keyNext, Data: key, Private: true}); err != nil {
			return err
		}
		_, err = s.stdout.Write(csr)
		return err
	case s.issue.cert != "":
		cert, err := os.ReadFile(s.issue.cert)
		if err != nil {
			return err
		}
		key, err := os.ReadFile(keyNext)
		if err != nil {
			return err
		}
		return swapCertificate(ctx, s, dir, name, cert, key, false)
	}
	ca, err := loadIssuer(args[0])
	if err != nil {
		return err
	}
	cert, key, err := issue(leafTemplate(name, x509.ExtKeyUsageClientAuth), &ca, s.issue.days)
	if err != nil {
		return err
	}
	return swapCertificate(ctx, s, dir, name, cert, key, true)
}

func swapCertificate(ctx context.Context, s session, dir, name string, cert, key []byte, writeKey bool) error {
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return fmt.Errorf("the certificate does not match %s: %w", clientKey+nextSuffix, err)
	}
	if commonName := pair.Leaf.Subject.CommonName; commonName != name {
		return fmt.Errorf("the certificate names %q, not the profile's %q", commonName, name)
	}
	client, err := openProfile(s)
	if err != nil {
		return err
	}
	keyFile, certFile := filepath.Join(dir, clientKey), filepath.Join(dir, clientCert)
	keyNext, certNext := keyFile+nextSuffix, certFile+nextSuffix
	next := []cmdline.NewFile{{Path: certNext, Data: cert}}
	if writeKey {
		next = append(next, cmdline.NewFile{Path: keyNext, Data: key, Private: true})
	}
	if err := cmdline.WriteAllNew(next...); err != nil {
		return err
	}
	moves := [][2]string{{keyNext, keyFile}, {certNext, certFile}}
	if _, err := client.RenewOperator(ctx, name, cert); err != nil {
		if answer, ok := errors.AsType[*admin.Error](err); ok && answer.Status < http.StatusInternalServerError {
			errs := []error{err}
			for _, file := range next {
				errs = append(errs, os.Remove(file.Path))
			}
			return errors.Join(errs...)
		}
		return fmt.Errorf("%w; if the profile is refused from now on, the renewal went through: %s", err, byHand(moves))
	}
	for i, move := range moves {
		if err := os.Rename(move[0], move[1]); err != nil {
			return fmt.Errorf("%w; the renewal went through: %s", err, byHand(moves[i:]))
		}
	}
	return nil
}

func byHand(moves [][2]string) string {
	steps := make([]string, len(moves))
	for i, move := range moves {
		steps[i] = "rename " + move[0] + " to " + move[1]
	}
	return strings.Join(steps, ", then ")
}
