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
	for _, args := range [][]string{{"ca", i.caDir}, {"server", i.caDir, "localhost", "admin.internal"}, {"profile", i.caDir, "primary", "https://localhost:3101"}} {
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
		{"server", filepath.Join(in.caDir, "admin-server.pem"), x509.VerifyOptions{Roots: roots, DNSName: "localhost", KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}},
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
	files := snapshot(t, profile)
	if files[filepath.Join(profile, "url")] != "https://localhost:3101\n" || files[filepath.Join(profile, "ca.pem")] != snapshot(t, in.caDir)[filepath.Join(in.caDir, "ca.pem")] {
		t.Fatalf("profile = %v, want the url and a copy of ca.pem", files)
	}
}

func TestRerunningACertsCommandRefusesAndLeavesTheFilesUnchanged(t *testing.T) {
	in := newInstall(t)
	in.issueAll(t)
	before := snapshot(t, in.caDir, in.home)
	tests := []struct {
		name     string
		args     []string
		existing string
	}{
		{"ca", []string{"ca", in.caDir}, filepath.Join(in.caDir, "ca.pem")},
		{"server", []string{"server", in.caDir, "localhost"}, filepath.Join(in.caDir, "admin-server.pem")},
		{"profile", []string{"profile", in.caDir, "primary", "https://localhost:3101"}, filepath.Join(in.home, "primary")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := in.certs(t, tt.args...)

			if err == nil || !strings.Contains(err.Error(), tt.existing+" already exists, refusing to overwrite it") {
				t.Fatalf("error = %v, want a refusal naming %s", err, tt.existing)
			}
			if after := snapshot(t, in.caDir, in.home); !reflect.DeepEqual(after, before) {
				t.Fatalf("files changed: %v, want %v", slices.Sorted(maps.Keys(after)), slices.Sorted(maps.Keys(before)))
			}
		})
	}
}

func TestRejectedCertsCommandsNameTheProblemAndWriteNothing(t *testing.T) {
	in := newInstall(t)
	if err := in.certs(t, "ca", in.caDir); err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	before := snapshot(t, in.caDir, in.home, empty)
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"server with no DNS name", []string{"server", in.caDir}, "arg(s)"},
		{"server with an empty DNS name", []string{"server", in.caDir, "localhost", ""}, "<dns>: empty"},
		{"server from a dir without a CA key", []string{"server", empty, "localhost"}, filepath.Join(empty, "ca.key")},
		{"profile from a dir without a CA key", []string{"profile", empty, "primary", "https://localhost"}, filepath.Join(empty, "ca.key")},
		{"profile named _default", []string{"profile", in.caDir, "_default", "https://localhost"}, `invalid profile name "_default"`},
		{"profile named ../x", []string{"profile", in.caDir, "../x", "https://localhost"}, `invalid profile name "../x"`},
		{"profile named a/b", []string{"profile", in.caDir, "a/b", "https://localhost"}, `invalid profile name "a/b"`},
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
