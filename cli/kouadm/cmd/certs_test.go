package cmd_test

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/mldsa"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/cli/kouadm/cmd"
)

type install struct {
	caDir string
	home  string
}

func newInstall(t *testing.T) install {
	t.Helper()
	return install{caDir: filepath.Join(t.TempDir(), "ca"), home: filepath.Join(t.TempDir(), "kouadm")}
}

func (i install) certs(t *testing.T, args ...string) error {
	t.Helper()
	return i.kouadm(t, append([]string{"certs"}, args...)...)
}

func (i install) kouadm(t *testing.T, args ...string) error {
	t.Helper()
	var stdout bytes.Buffer
	err := cmd.Run(t.Context(), args, i.home, &stdout, io.Discard)
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want nothing", stdout.String())
	}
	return err
}

func (i install) issueAll(t *testing.T) {
	t.Helper()
	for _, args := range [][]string{{"certs", "ca", i.caDir}, {"certs", "server", i.caDir, "localhost", "127.0.0.1"}, {"operators", "add", "--new-key", i.caDir, "primary", "--url", "https://localhost:3102", "--no-link"}} {
		if err := i.kouadm(t, args...); err != nil {
			t.Fatalf("kouadm %s: %v", strings.Join(args, " "), err)
		}
	}
}

func snapshot(t *testing.T, dirs ...string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, dir := range dirs {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			files[path] = string(data)
			return err
		})
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	return files
}

func readCert(t *testing.T, path string) *x509.Certificate {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		t.Fatalf("%s holds no CERTIFICATE block", path)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestIssuedCertificatesChainToTheCAForTheirRole(t *testing.T) {
	in := newInstall(t)

	in.issueAll(t)

	profile := filepath.Join(in.home, "primary")
	roots := x509.NewCertPool()
	roots.AddCert(readCert(t, filepath.Join(in.caDir, "ca.pem")))
	leaves := []struct {
		name string
		cert string
		opts x509.VerifyOptions
	}{
		{"server by DNS name", filepath.Join(in.caDir, "admin-server.pem"), x509.VerifyOptions{Roots: roots, DNSName: "localhost", KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}},
		{"server by IP address", filepath.Join(in.caDir, "admin-server.pem"), x509.VerifyOptions{Roots: roots, DNSName: "127.0.0.1", KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}},
		{"client", filepath.Join(profile, "client.pem"), x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}},
	}
	for _, leaf := range leaves {
		cert := readCert(t, leaf.cert)
		if _, err := cert.Verify(leaf.opts); err != nil || cert.PublicKeyAlgorithm != x509.MLDSA {
			t.Fatalf("%s certificate: verify = %v, key = %v, want an ML-DSA leaf of the CA", leaf.name, err, cert.PublicKeyAlgorithm)
		}
	}
	for _, key := range []string{filepath.Join(in.caDir, "ca.key"), filepath.Join(in.caDir, "admin-server.key"), filepath.Join(profile, "client.key")} {
		if info, err := os.Stat(key); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: stat = %v, %v, want mode 0600", key, info, err)
		}
	}
	url, err := os.ReadFile(filepath.Join(profile, "url"))
	if err != nil || string(url) != "https://localhost:3102\n" {
		t.Fatalf("profile url = %q, %v, want https://localhost:3102", url, err)
	}
	ca, _ := os.ReadFile(filepath.Join(in.caDir, "ca.pem"))
	if copied, err := os.ReadFile(filepath.Join(profile, "ca.pem")); err != nil || !bytes.Equal(copied, ca) {
		t.Fatalf("profile ca.pem = %v, want a copy of ca.pem", err)
	}
}

func TestProfileLandsInHomeConfigWhenXDGConfigHomeIsRelative(t *testing.T) {
	in, userHome := newInstall(t), t.TempDir()
	in.home = ""
	t.Setenv("HOME", userHome)
	t.Setenv("XDG_CONFIG_HOME", ".config")
	if err := in.certs(t, "ca", in.caDir); err != nil {
		t.Fatal(err)
	}

	err := in.kouadm(t, "operators", "add", "--new-key", in.caDir, "primary", "--url", "https://localhost:3102", "--no-link")

	if _, statErr := os.Stat(filepath.Join(userHome, ".config", "kouadm", "primary", "url")); err != nil || statErr != nil {
		t.Fatalf("profile = %v, stat = %v, want it under $HOME/.config/kouadm", err, statErr)
	}
}

func TestTheCALastsTenYearsAndServerAndOperatorCertificatesADefaultYearOrTheGivenDays(t *testing.T) {
	in := newInstall(t)
	in.issueAll(t)
	if err := in.kouadm(t, "operators", "add", "--new-key", in.caDir, "bob", "--url", "https://localhost:3102", "--no-link", "--days", "30"); err != nil {
		t.Fatal(err)
	}
	shortCA := filepath.Join(t.TempDir(), "ca")
	if err := in.kouadm(t, "certs", "ca", shortCA); err != nil {
		t.Fatal(err)
	}
	if err := in.kouadm(t, "certs", "server", shortCA, "localhost", "--days", "30"); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		cert string
		days int
	}{
		{"CA", filepath.Join(in.caDir, "ca.pem"), 3650},
		{"server by default", filepath.Join(in.caDir, "admin-server.pem"), 365},
		{"server with --days 30", filepath.Join(shortCA, "admin-server.pem"), 30},
		{"operator by default", filepath.Join(in.home, "primary", "client.pem"), 365},
		{"operator with --days 30", filepath.Join(in.home, "bob", "client.pem"), 30},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cert := readCert(t, tt.cert)

			if got, want := cert.NotAfter.Sub(cert.NotBefore), time.Duration(tt.days)*24*time.Hour; got != want {
				t.Fatalf("validity = %s, want %s", got, want)
			}
		})
	}
}

func writeRequest(t *testing.T, key crypto.Signer, name string, tamper bool) string {
	t.Helper()
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: name}}, key)
	if err != nil {
		t.Fatal(err)
	}
	if tamper {
		der[len(der)-1] ^= 0xff
	}
	path := filepath.Join(t.TempDir(), "request.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestRejectedCertsAndOperatorsAddNameTheProblemAndWriteNothing(t *testing.T) {
	in := newInstall(t)
	in.issueAll(t)
	empty := t.TempDir()
	serverless := filepath.Join(t.TempDir(), "ca")
	if err := in.kouadm(t, "certs", "ca", serverless); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, in.caDir, in.home, empty, serverless)
	refused := func(path string) string { return path + " already exists, refusing to overwrite it" }
	caExpiry := readCert(t, filepath.Join(in.caDir, "ca.pem")).NotAfter.UTC().Format(time.DateOnly)
	mldsaKey, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}
	ecdsaKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	request := func(path string) []string {
		return []string{"operators", "add", in.caDir, "bob", "--csr", path, "--out", empty}
	}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"ca rerun", []string{"certs", "ca", in.caDir}, refused(filepath.Join(in.caDir, "ca.pem"))},
		{"server rerun", []string{"certs", "server", in.caDir, "localhost"}, refused(filepath.Join(in.caDir, "admin-server.pem"))},
		{"add rerun", []string{"operators", "add", "--new-key", in.caDir, "primary", "--no-link", "--url", "https://localhost:3102"}, refused(filepath.Join(in.home, "primary"))},
		{"server with no host", []string{"certs", "server", in.caDir}, "arg(s)"},
		{"server with an empty host", []string{"certs", "server", in.caDir, "localhost", ""}, "<host>: empty"},
		{"server from a dir without a CA", []string{"certs", "server", empty, "localhost"}, filepath.Join(empty, "ca.pem")},
		{"add from a dir without a CA", []string{"operators", "add", "--new-key", empty, "secondary", "--no-link", "--url", "https://localhost"}, filepath.Join(empty, "ca.pem")},
		{"add with a plain http URL", []string{"operators", "add", "--new-key", in.caDir, "secondary", "--no-link", "--url", "http://localhost"}, `URL "http://localhost" is not https://`},
		{"add named ../x", []string{"operators", "add", "--new-key", in.caDir, "../x", "--no-link", "--url", "https://localhost"}, `invalid operator name: must be 1 to 64 characters of A-Z, a-z, 0-9, '.', '_' or '-', and not ., .. or _default, not "../x"`},
		{"empty --home", []string{"--home", "", "operators", "add", "--new-key", in.caDir, "secondary", "--no-link", "--url", "https://localhost"}, "--home: empty"},
		{"empty --out", []string{"operators", "add", "--new-key", in.caDir, "secondary", "--no-link", "--url", "https://localhost", "--out", ""}, "--out: empty"},
		{"empty --url", []string{"operators", "add", "--new-key", in.caDir, "secondary", "--no-link", "--url", ""}, "--url: empty"},
		{"add with neither --csr nor --new-key", []string{"operators", "add", in.caDir, "secondary"}, "add takes exactly one of --csr and --new-key"},
		{"add with both --csr and --new-key", []string{"operators", "add", in.caDir, "secondary", "--csr", "x.csr", "--new-key"}, "add takes exactly one of --csr and --new-key"},
		{"--no-link without --url", []string{"operators", "add", "--new-key", in.caDir, "secondary", "--no-link"}, "--no-link: needs --url"},
		{"--url without --no-link", []string{"operators", "add", "--new-key", in.caDir, "secondary", "--url", "https://localhost"}, "--url: only with --no-link"},
		{"--days 0", []string{"operators", "add", "--new-key", in.caDir, "secondary", "--no-link", "--url", "https://localhost", "--days", "0"}, "--days 0: must be at least 1"},
		{"--days past the CA", []string{"operators", "add", "--new-key", in.caDir, "secondary", "--no-link", "--url", "https://localhost", "--days", "3651"}, "would outlive the CA, which expires on " + caExpiry},
		{"server outliving the CA", []string{"certs", "server", serverless, "localhost", "--days", "3651"}, "would outlive the CA, which expires on " + readCert(t, filepath.Join(serverless, "ca.pem")).NotAfter.UTC().Format(time.DateOnly)},
		{"request with an ECDSA key", request(writeRequest(t, ecdsaKey, "bob", false)), "carries no ML-DSA key"},
		{"request naming another operator", request(writeRequest(t, mldsaKey, "alice", false)), `names "alice", not "bob"`},
		{"request with a broken signature", request(writeRequest(t, mldsaKey, "bob", true)), "signature"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := in.kouadm(t, tt.args...)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to name %q", err, tt.want)
			}
			if after := snapshot(t, in.caDir, in.home, empty, serverless); !reflect.DeepEqual(after, before) {
				t.Fatalf("files = %v, want %v", slices.Sorted(maps.Keys(after)), slices.Sorted(maps.Keys(before)))
			}
		})
	}
}

func (i install) issueProfile(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	err := cmd.Run(t.Context(), append([]string{"operators", "add", "--new-key", i.caDir, "bob", "--url", "https://localhost:3102"}, args...), i.home, &stdout, &stderr)
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want nothing", stdout.String())
	}
	return stderr.String(), err
}

func TestProfileIssuedWithoutRegisteringNamesTheCommandRegisteringIt(t *testing.T) {
	in, out, odd := newInstall(t), filepath.Join(t.TempDir(), "elsewhere"), filepath.Join(t.TempDir(), "hand o'ver")
	if err := in.certs(t, "ca", in.caDir); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		args    []string
		home    string
		printed string
	}{
		{"into the home", nil, in.home, in.home},
		{"into --out", []string{"--out", out}, out, out},
		{"into a folder the shell must quote", []string{"--out", odd}, odd, "'" + strings.ReplaceAll(odd, "'", `'\''`) + "'"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stderr, err := in.issueProfile(t, append(tt.args, "--no-link")...)

			if want := "Link it with: kouadm --home " + tt.printed + " operators link bob\n"; err != nil || stderr != want {
				t.Fatalf("profile = %v, stderr = %q, want %q", err, stderr, want)
			}
			if _, err := os.Stat(filepath.Join(tt.home, "bob", "client.pem")); err != nil {
				t.Fatalf("client.pem: %v, want it in %s", err, tt.home)
			}
		})
	}
}

func TestProfileOutLeavesTheHomeUntouched(t *testing.T) {
	in, out := newInstall(t), t.TempDir()
	in.issueAll(t)
	if err := cmd.Run(t.Context(), []string{"profiles", "use", "primary"}, in.home, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, in.home)

	_, err := in.issueProfile(t, "--out", out, "--no-link")

	written := slices.Sorted(maps.Keys(snapshot(t, out)))
	want := []string{filepath.Join(out, "bob", "ca.pem"), filepath.Join(out, "bob", "client.key"), filepath.Join(out, "bob", "client.pem"), filepath.Join(out, "bob", "url")}
	if err != nil || !slices.Equal(written, want) || !reflect.DeepEqual(snapshot(t, in.home), before) {
		t.Fatalf("profile = %v, --out holds %v, want %v and the home untouched", err, written, want)
	}
}

func TestHomeFlagOverridesTheEnvironmentForWritingProfiles(t *testing.T) {
	in, flagHome := newInstall(t), t.TempDir()
	if err := in.certs(t, "ca", in.caDir); err != nil {
		t.Fatal(err)
	}

	issued := cmd.Run(t.Context(), []string{"--home", flagHome, "operators", "add", "--new-key", in.caDir, "bob", "--url", "https://localhost:3102", "--no-link"}, in.home, io.Discard, io.Discard)
	used := cmd.Run(t.Context(), []string{"--home", flagHome, "profiles", "use", "bob"}, in.home, io.Discard, io.Discard)

	defaultProfile, err := os.ReadFile(filepath.Join(flagHome, "_default"))
	if issued != nil || used != nil || err != nil || string(defaultProfile) != "bob\n" {
		t.Fatalf("profile = %v, use = %v, _default = %q (%v), want bob issued and made the default in --home", issued, used, defaultProfile, err)
	}
	if _, err := os.Stat(in.home); !os.IsNotExist(err) {
		t.Fatalf("environment home stat = %v, want it never created", err)
	}
}
