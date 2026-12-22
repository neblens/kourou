package cmd_test

import (
	"bytes"
	"crypto/x509"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/neblens/kourou/cli/kouadm/cmd"
)

const release = "v1.2.0"

func (i install) compose(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	err := cmd.Run(t.Context(), append([]string{"compose", "init"}, args...), i.home, &stdout, io.Discard)
	return stdout.String(), err
}

func (i install) project(t *testing.T, args ...string) (string, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "kourou")
	out, err := i.compose(t, append([]string{dir, "--ca", i.caDir, "--version", release}, args...)...)
	if err != nil {
		t.Fatalf("compose init: %v", err)
	}
	return dir, out
}

func tree(t *testing.T, root string) map[string]string {
	t.Helper()
	paths := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			paths[path] = "dir"
			return err
		}
		data, err := os.ReadFile(path)
		paths[path] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return paths
}

func readEnv(t *testing.T, path string) map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for line := range strings.Lines(string(data)) {
		key, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "=")
		env[key] = value
	}
	return env
}

func TestComposeInitWritesTheEmbeddedComposeFileAndAnEnvWithFreshPasswords(t *testing.T) {
	in := newInstall(t)

	dir, _ := in.project(t, "--with-ca")

	want, _ := os.ReadFile("compose.yaml")
	if got, err := os.ReadFile(filepath.Join(dir, "compose.yaml")); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("compose.yaml = %v, want the embedded compose file", err)
	}
	env, passwords := readEnv(t, filepath.Join(dir, ".env")), map[string]bool{}
	for _, key := range []string{"POSTGRES_PASSWORD", "API_DB_PASSWORD", "DEVICES_DB_PASSWORD", "ADMIN_DB_PASSWORD"} {
		if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(env[key]) {
			t.Fatalf("%s is not 64 hex characters", key)
		}
		passwords[env[key]] = true
		delete(env, key)
	}
	if want := map[string]string{"KOUROU_VERSION": release, "DEVICES_URL": "http://localhost:3101"}; len(passwords) != 4 || !reflect.DeepEqual(env, want) {
		t.Fatalf(".env = %d distinct passwords and %v, want 4 and %v", len(passwords), env, want)
	}
}

func TestComposeInitWritesLinkKeysWhosePublicKeyVerifiesThePrivateOne(t *testing.T) {
	in := newInstall(t)

	dir, _ := in.project(t, "--with-ca")

	verifyLinkKeys(t, filepath.Join(dir, "secrets"))
}

func TestComposeInitCertificatesChainToTheCAForEveryAdminHost(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		operator string
		hosts    []string
		url      string
	}{
		{"defaults", nil, "admin", []string{"localhost"}, "https://localhost:3102"},
		{"two hosts", []string{"--admin-host", "admin.example.com", "--admin-host", "192.0.2.10", "--operator", "ops"}, "ops", []string{"admin.example.com", "192.0.2.10"}, "https://admin.example.com:3102"},
		{"IPv6 host", []string{"--admin-host", "::1", "--operator", "v6"}, "v6", []string{"::1"}, "https://[::1]:3102"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := newInstall(t)
			if err := in.certs(t, "ca", in.caDir); err != nil {
				t.Fatal(err)
			}

			dir, _ := in.project(t, tt.args...)

			ca, _ := os.ReadFile(filepath.Join(in.caDir, "ca.pem"))
			if copied, err := os.ReadFile(filepath.Join(dir, "secrets", "ca.pem")); err != nil || !bytes.Equal(copied, ca) {
				t.Fatalf("secrets/ca.pem = %v, want a copy of ca.pem", err)
			}
			roots := x509.NewCertPool()
			roots.AddCert(readCert(t, filepath.Join(in.caDir, "ca.pem")))
			server := readCert(t, filepath.Join(dir, "secrets", "admin-server.pem"))
			for _, host := range tt.hosts {
				if _, err := server.Verify(x509.VerifyOptions{Roots: roots, DNSName: host, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
					t.Fatalf("server certificate for %s: %v", host, err)
				}
			}
			profile := filepath.Join(in.home, tt.operator)
			if _, err := readCert(t, filepath.Join(profile, "client.pem")).Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
				t.Fatalf("client certificate: %v", err)
			}
			if url, err := os.ReadFile(filepath.Join(profile, "url")); err != nil || string(url) != tt.url+"\n" {
				t.Fatalf("profile url = %q, %v, want %s", url, err, tt.url)
			}
		})
	}
}

func TestComposeInitWritesOnlyTheProjectFilesAndKeepsPrivateOnesPrivate(t *testing.T) {
	in := newInstall(t)

	dir, _ := in.project(t, "--with-ca")

	files := map[string]fs.FileMode{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		rel, _ := filepath.Rel(dir, path)
		files[rel] = info.Mode().Perm()
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, public := range []string{".", "compose.yaml", "secrets/link-signing.pub", "secrets/admin-server.pem", "secrets/ca.pem"} {
		delete(files, public)
	}
	want := map[string]fs.FileMode{".env": 0o600, "secrets": 0o700, "secrets/link-signing.key": 0o600, "secrets/admin-server.key": 0o600, "storage": 0o700}
	if !reflect.DeepEqual(files, want) {
		t.Fatalf("project = %v, want %v and the public files", files, want)
	}
	caKey, _ := os.ReadFile(filepath.Join(in.caDir, "ca.key"))
	for path, data := range tree(t, dir) {
		if strings.Contains(data, string(caKey)) {
			t.Fatalf("%s holds the CA key", path)
		}
	}
}

func TestComposeInitPrintsTheNextStepsAndNoSecret(t *testing.T) {
	relative := t.TempDir()
	t.Chdir(relative)
	tests := []struct {
		name string
		home string
		flag string
	}{
		{"default home", "", ""},
		{"relative home, made absolute for after cd", "kouadm", "--home " + filepath.Join(relative, "kouadm") + " "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CONFIG_HOME", "")
			in := newInstall(t)
			in.home = tt.home

			dir, out := in.project(t, "--with-ca")

			want := fmt.Sprintf("Compose project for Kourou %s written to %s, operator profile admin added.\nNext:\n  cd %[2]s\n  sudo chown -R 65532:65532 secrets storage\n  kouadm compose up .\n  kouadm %[3]soperators link admin\n  kouadm %[3]s--profile admin organizations list\n", release, dir, tt.flag)
			if out != want {
				t.Fatalf("output = %q, want %q", out, want)
			}
		})
	}
}

func TestComposeInitOnS3LeavesTheBucketSettingsForTheOperatorToFill(t *testing.T) {
	in := newInstall(t)

	dir, out := in.project(t, "--with-ca", "--storage", "s3")

	env := readEnv(t, filepath.Join(dir, ".env"))
	want := map[string]string{"STORAGE_DRIVER": "s3", "S3_ENDPOINT": "", "S3_REGION": "", "S3_BUCKET": "", "API_S3_ACCESS_KEY_ID": "", "API_S3_SECRET_ACCESS_KEY": "", "DEVICES_S3_ACCESS_KEY_ID": "", "DEVICES_S3_SECRET_ACCESS_KEY": "", "ADMIN_S3_ACCESS_KEY_ID": "", "ADMIN_S3_SECRET_ACCESS_KEY": ""}
	for key, value := range want {
		if got, ok := env[key]; !ok || got != value {
			t.Fatalf(".env %s = %q (set %v), want %q", key, got, ok, value)
		}
	}
	if step := "  edit .env: set S3_ENDPOINT, S3_BUCKET and the S3 access keys\n  kouadm compose up .\n"; !strings.Contains(out, step) {
		t.Fatalf("output = %q, want the step %q", out, step)
	}
}

func TestComposeInitWithOpenBaoAddsItsServiceAndLeavesTheTokensToTheOperator(t *testing.T) {
	in := newInstall(t)
	defer syscall.Umask(syscall.Umask(0o077))

	dir, out := in.project(t, "--with-ca", "--storage", "s3", "--with-openbao")

	for written, embedded := range map[string]string{"compose.yaml": "compose.yaml", "compose.override.yaml": "compose.openbao.yaml", "openbao.hcl": "openbao.hcl"} {
		want, _ := os.ReadFile(embedded)
		if got, err := os.ReadFile(filepath.Join(dir, written)); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%s = %v, want the embedded %s", written, err, embedded)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "openbao.hcl")); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("openbao.hcl = %v, %v, want it readable by OpenBao's user under any umask", info, err)
	}
	keys := map[string]string{}
	for key, value := range readEnv(t, filepath.Join(dir, ".env")) {
		if strings.Contains(key, "MASTER_KEY") {
			keys[key] = value
		}
	}
	want := map[string]string{"API_MASTER_KEY_DRIVER": "transit", "API_MASTER_KEY_URL": "http://openbao:8200/v1/transit", "API_MASTER_KEY_NAME": "kourou", "DEVICES_MASTER_KEY_DRIVER": "transit", "DEVICES_MASTER_KEY_URL": "http://openbao:8200/v1/transit", "DEVICES_MASTER_KEY_NAME": "kourou"}
	if !reflect.DeepEqual(keys, want) {
		t.Fatalf(".env master key settings = %v, want %v", keys, want)
	}
	if steps := "  edit .env: set S3_ENDPOINT, S3_BUCKET and the S3 access keys\n  set up OpenBao with the guide Encrypt a Compose install with OpenBao\n  kouadm compose up .\n"; !strings.Contains(out, steps) {
		t.Fatalf("output = %q, want the steps %q", out, steps)
	}
}

func TestRejectedComposeInitNamesTheProblemAndWritesNothing(t *testing.T) {
	root := t.TempDir()
	in := install{caDir: filepath.Join(root, "ca"), home: filepath.Join(root, "kouadm")}
	if err := in.certs(t, "ca", in.caDir); err != nil {
		t.Fatal(err)
	}
	if err := in.kouadm(t, "operators", "add", "--new-key", in.caDir, "taken", "--url", "https://localhost:3102", "--no-link"); err != nil {
		t.Fatal(err)
	}
	full, file, fresh, newCA := filepath.Join(root, "full"), filepath.Join(root, "file"), filepath.Join(root, "kourou"), filepath.Join(root, "new-ca")
	if err := os.Mkdir(full, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(full, "notes"), file} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	before := tree(t, root)
	withNewCA := []string{"--ca", newCA, "--with-ca", "--version", release}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"non-empty dir", append([]string{full}, withNewCA...), full + " is not an empty directory"},
		{"dir is a file", append([]string{file}, withNewCA...), file + " is not an empty directory"},
		{"no --ca", []string{fresh, "--version", release}, `required flag(s) "ca" not set`},
		{"empty --ca", []string{fresh, "--ca", "", "--version", release}, "--ca: empty"},
		{"--ca without a CA", []string{fresh, "--ca", newCA, "--version", release}, filepath.Join(newCA, "ca.pem")},
		{"--with-ca over an existing CA", []string{fresh, "--ca", in.caDir, "--with-ca", "--version", release}, filepath.Join(in.caDir, "ca.pem") + " already exists, refusing to overwrite it"},
		{"existing operator profile", append([]string{fresh, "--operator", "taken"}, withNewCA...), filepath.Join(in.home, "taken") + " already exists, refusing to overwrite it"},
		{"invalid operator name", append([]string{fresh, "--operator", "../x"}, withNewCA...), `invalid operator name: must be 1 to 64 characters of A-Z, a-z, 0-9, '.', '_' or '-', and not ., .. or _default, not "../x"`},
		{"relative devices URL", append([]string{fresh, "--devices-url", "/devices"}, withNewCA...), `--devices-url "/devices"`},
		{"ftp devices URL", append([]string{fresh, "--devices-url", "ftp://devices.example.com"}, withNewCA...), `--devices-url "ftp://devices.example.com"`},
		{"devices URL with no host", append([]string{fresh, "--devices-url", "https://"}, withNewCA...), `--devices-url "https://"`},
		{"devices URL with a dollar", append([]string{fresh, "--devices-url", "https://devices.example.com/$HOME"}, withNewCA...), `--devices-url "https://devices.example.com/$HOME"`},
		{"--ca is the project dir", []string{fresh, "--ca", fresh, "--with-ca", "--version", release}, "--ca " + fresh + " is inside " + fresh},
		{"--ca inside the project dir", []string{fresh, "--ca", filepath.Join(fresh, "secrets"), "--with-ca", "--version", release}, "--ca " + filepath.Join(fresh, "secrets") + " is inside " + fresh},
		{"empty admin host", append([]string{fresh, "--admin-host", ""}, withNewCA...), "--admin-host: empty"},
		{"unknown storage", append([]string{fresh, "--storage", "ftp"}, withNewCA...), `--storage "ftp" is unknown: use fs or s3`},
		{"no release version", []string{fresh, "--ca", newCA, "--with-ca"}, "pass --version"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := in.compose(t, tt.args...)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to name %q", err, tt.want)
			}
			if after := tree(t, root); !reflect.DeepEqual(after, before) {
				t.Fatalf("files = %v, want %v", slices.Sorted(maps.Keys(after)), slices.Sorted(maps.Keys(before)))
			}
		})
	}
}

func TestComposeInitFailingAfterWritingRemovesTheProjectAndKeepsTheNewCA(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only profiles home")
	}
	in := newInstall(t)
	if err := os.Mkdir(in.home, 0o500); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "kourou")

	_, err := in.compose(t, dir, "--ca", in.caDir, "--with-ca", "--version", release)

	_, statErr := os.Stat(dir)
	if err == nil || !strings.Contains(err.Error(), "the new CA in "+in.caDir+" stays") || !os.IsNotExist(statErr) {
		t.Fatalf("error = %v, project stat = %v, want the failure, the project gone and the CA kept", err, statErr)
	}
	if err := in.certs(t, "server", in.caDir, "localhost"); err != nil {
		t.Fatalf("certs server from the kept CA: %v", err)
	}
}

func TestComposeInitFailingAfterWritingEmptiesAFolderThatAlreadyExisted(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into a read-only profiles home")
	}
	in, dir := newInstall(t), t.TempDir()
	if err := os.Mkdir(in.home, 0o500); err != nil {
		t.Fatal(err)
	}

	_, err := in.compose(t, dir, "--ca", in.caDir, "--with-ca", "--version", release, "--with-openbao")

	left, readErr := os.ReadDir(dir)
	if err == nil || readErr != nil || len(left) > 0 {
		t.Fatalf("error = %v, folder = %v, %v, want the failure and an empty folder", err, left, readErr)
	}
}

func TestComposeFilePrintsTheEmbeddedComposeFile(t *testing.T) {
	in := newInstall(t)
	var stdout bytes.Buffer

	err := cmd.Run(t.Context(), []string{"compose", "file"}, in.home, &stdout, io.Discard)

	want, _ := os.ReadFile("compose.yaml")
	if err != nil || !bytes.Equal(stdout.Bytes(), want) {
		t.Fatalf("compose file = %v, want the embedded compose file on stdout", err)
	}
}
