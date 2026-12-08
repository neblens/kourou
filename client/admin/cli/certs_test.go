package cli_test

import (
	"bytes"
	"crypto/x509"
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

	"github.com/neblens/kourou/client/admin/cli"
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
	var stdout bytes.Buffer
	err := cli.Run(t.Context(), append([]string{"certs"}, args...), i.home, &stdout, io.Discard)
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want nothing", stdout.String())
	}
	return err
}

func (i install) issueAll(t *testing.T) {
	t.Helper()
	for _, args := range [][]string{{"ca", i.caDir}, {"server", i.caDir, "localhost", "127.0.0.1"}, {"profile", i.caDir, "primary", "https://localhost:3101"}} {
		if err := i.certs(t, args...); err != nil {
			t.Fatalf("kouadm certs %s: %v", strings.Join(args, " "), err)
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
	if err != nil || string(url) != "https://localhost:3101\n" {
		t.Fatalf("profile url = %q, %v, want https://localhost:3101", url, err)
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

	err := in.certs(t, "profile", in.caDir, "primary", "https://localhost:3101")

	if _, statErr := os.Stat(filepath.Join(userHome, ".config", "kouadm", "primary", "url")); err != nil || statErr != nil {
		t.Fatalf("profile = %v, stat = %v, want it under $HOME/.config/kouadm", err, statErr)
	}
}

func TestRejectedCertsCommandsNameTheProblemAndWriteNothing(t *testing.T) {
	in := newInstall(t)
	in.issueAll(t)
	empty := t.TempDir()
	before := snapshot(t, in.caDir, in.home, empty)
	refused := func(path string) string { return path + " already exists, refusing to overwrite it" }
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"ca rerun", []string{"ca", in.caDir}, refused(filepath.Join(in.caDir, "ca.pem"))},
		{"server rerun", []string{"server", in.caDir, "localhost"}, refused(filepath.Join(in.caDir, "admin-server.pem"))},
		{"profile rerun", []string{"profile", in.caDir, "primary", "https://localhost:3101"}, refused(filepath.Join(in.home, "primary"))},
		{"server with no host", []string{"server", in.caDir}, "arg(s)"},
		{"server with an empty host", []string{"server", in.caDir, "localhost", ""}, "<host>: empty"},
		{"server from a dir without a CA", []string{"server", empty, "localhost"}, filepath.Join(empty, "ca.pem")},
		{"profile from a dir without a CA", []string{"profile", empty, "secondary", "https://localhost"}, filepath.Join(empty, "ca.pem")},
		{"profile with a plain http URL", []string{"profile", in.caDir, "secondary", "http://localhost"}, `URL "http://localhost" is not https://`},
		{"profile named _default", []string{"profile", in.caDir, "_default", "https://localhost"}, `invalid profile name "_default"`},
		{"profile named ../x", []string{"profile", in.caDir, "../x", "https://localhost"}, `invalid profile name "../x"`},
		{"profile named a/b", []string{"profile", in.caDir, "a/b", "https://localhost"}, `invalid profile name "a/b"`},
		{"profile named .", []string{"profile", in.caDir, ".", "https://localhost"}, `invalid profile name "."`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := in.certs(t, tt.args...)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to name %q", err, tt.want)
			}
			if after := snapshot(t, in.caDir, in.home, empty); !reflect.DeepEqual(after, before) {
				t.Fatalf("files = %v, want %v", slices.Sorted(maps.Keys(after)), slices.Sorted(maps.Keys(before)))
			}
		})
	}
}
