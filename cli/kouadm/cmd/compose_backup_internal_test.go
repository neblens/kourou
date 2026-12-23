package cmd

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

type fakeDocker struct {
	calls         []dockerCall
	volumeExists  bool
	rolesError    error
	stopError     error
	dumpError     error
	startError    error
	config        string
	sealed        bool
	pending       string
	silent        string
	tokens        []string
	renewFailures map[string]string
	copyError     error
	copies        int
}

func (d *fakeDocker) run(_ context.Context, env []string, name string, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	var input []byte
	if stdin != nil && name != "stty" {
		var err error
		if input, err = io.ReadAll(stdin); err != nil {
			return err
		}
	}
	d.calls = append(d.calls, dockerCall{name, args, string(input)})
	switch {
	case slices.Contains(args, "volume") && d.volumeExists:
		_, err := io.WriteString(stdout, "kourou_postgres\n")
		return err
	case slices.Contains(args, "config"):
		_, err := io.WriteString(stdout, cmp.Or(d.config, plainProject))
		return err
	case slices.Contains(args, saveOpenBao):
		if d.copies--; d.copyError != nil && d.copies < 0 {
			return d.copyError
		}
		_, err := io.WriteString(stdout, openBaoCopy)
		return err
	case slices.Contains(args, "unseal"):
		d.sealed = false
		_, err := io.WriteString(stdout, "Unseal Key (will be hidden): ")
		return err
	case slices.Contains(args, createMigrateToken):
		_, err := io.WriteString(stdout, "s.minted\n")
		return err
	case slices.Contains(args, renewToken):
		token := strings.TrimSpace(string(input))
		if failure := d.renewFailures[token]; failure != "" {
			_, _ = io.WriteString(stderr, failure)
			return errors.New("exit status 2")
		}
		_, err := fmt.Fprintf(stdout, `{"lease_duration":0,"auth":{"client_token":%q,"lease_duration":2764800}}`, token)
		return err
	case slices.Contains(args, "timeout"):
		return d.answer(args[len(args)-1], stdout)
	case args[len(args)-1] == "migrate" && d.pending != "":
		d.tokens = append(d.tokens, env...)
		if len(env) == 0 {
			_, _ = io.WriteString(stderr, d.pending)
			return errors.New("exit status 1")
		}
	case slices.Contains(args, "roles"):
		return d.rolesError
	case slices.Contains(args, "stop"):
		return d.stopError
	case slices.Contains(args, "start"):
		return d.startError
	case slices.Contains(args, "pg_dump"):
		if d.dumpError != nil {
			return d.dumpError
		}
		_, err := io.WriteString(stdout, "DUMP")
		return err
	}
	return nil
}

func composeCall(dir, stdin string, args ...string) dockerCall {
	return dockerCall{"docker", append([]string{"compose", "--project-directory", dir}, args...), stdin}
}

func newBackupProject(t *testing.T) (string, map[string]string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "kourou")
	files := map[string]string{
		composeName:                  "compose",
		envName:                      "POSTGRES_PASSWORD=x\n",
		"secrets/link-signing.key":   "key",
		"storage/objects/org/v/file": "build",
	}
	for path, data := range files {
		full := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir, files
}

func runCompose(t *testing.T, docker *fakeDocker, stdin io.Reader, args ...string) (string, error) {
	t.Helper()
	return runComposeWith(t, docker.run, stdin, io.Discard, args...)
}

func runComposeWith(t *testing.T, run runner, stdin io.Reader, stderr io.Writer, args ...string) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	s := &session{stdout: &stdout, stderr: stderr, stdin: stdin, run: run}
	err := execute(t.Context(), s, append([]string{"compose"}, args...))
	return stdout.String(), err
}

func archivedFiles(t *testing.T, archive string) map[string]string {
	t.Helper()
	files := map[string]string{}
	r := tar.NewReader(strings.NewReader(archive))
	for {
		h, err := r.Next()
		if err == io.EOF {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		files[h.Name] = string(data)
	}
}

func TestComposeBackupDumpsTheDatabaseWithTheServicesAPIStoppedAndArchivesTheProject(t *testing.T) {
	tests := []struct {
		name, config string
		plaintext    bool
	}{
		{"a release without OpenBao", plainProject, true},
		{"key service outside the project", externalProject, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, files := newBackupProject(t)
			docker := &fakeDocker{config: tt.config}
			var screen strings.Builder
			archive, err := runComposeWith(t, docker.run, nil, &screen, "backup", "--yes", dir, "-")
			if err != nil {
				t.Fatal(err)
			}
			if warned := strings.Contains(screen.String(), "in plaintext"); warned != tt.plaintext {
				t.Fatalf("screen = %q, want a warning about plaintext secrets: %t", screen.String(), tt.plaintext)
			}
			wantCalls := []dockerCall{
				composeCall(dir, "", "run", "--rm", "migrate", "migrate", "roles"),
				composeCall(dir, "", "config", "--format", "json"),
				composeCall(dir, "", "stop", "api"),
				composeCall(dir, "", "exec", "-T", "postgres", "pg_dump", "-U", "kourou", "-d", "kourou", "-Fc"),
				composeCall(dir, "", "start", "api"),
			}
			if !reflect.DeepEqual(docker.calls, wantCalls) {
				t.Fatalf("docker calls = %q, want %q", docker.calls, wantCalls)
			}
			files[dumpName] = "DUMP"
			if got := archivedFiles(t, archive); !reflect.DeepEqual(got, files) {
				t.Fatalf("archive = %q, want %q", got, files)
			}
		})
	}
}

func TestComposeBackupOnS3KeepsTheServicesAPIRunningWithoutAsking(t *testing.T) {
	tests := []struct {
		name string
		env  string
	}{
		{"plain", "STORAGE_DRIVER=s3\n"},
		{"quoted", "STORAGE_DRIVER=\"s3\"\n"},
		{"exported with a comment", "export STORAGE_DRIVER=s3 # bucket\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, files := newBackupProject(t)
			files[envName] = tt.env
			if err := os.WriteFile(filepath.Join(dir, envName), []byte(tt.env), 0o600); err != nil {
				t.Fatal(err)
			}
			docker := &fakeDocker{}

			archive, err := runCompose(t, docker, strings.NewReader(""), "backup", dir, "-")
			if err != nil {
				t.Fatal(err)
			}

			wantCalls := []dockerCall{
				composeCall(dir, "", "run", "--rm", "migrate", "migrate", "roles"),
				composeCall(dir, "", "config", "--format", "json"),
				composeCall(dir, "", "exec", "-T", "postgres", "pg_dump", "-U", "kourou", "-d", "kourou", "-Fc"),
			}
			if !reflect.DeepEqual(docker.calls, wantCalls) {
				t.Fatalf("docker calls = %q, want %q", docker.calls, wantCalls)
			}
			files[dumpName] = "DUMP"
			if got := archivedFiles(t, archive); !reflect.DeepEqual(got, files) {
				t.Fatalf("archive = %q, want %q", got, files)
			}
		})
	}
}

func TestComposeBackupOnLocalStorageAsksBeforeStoppingTheServicesAPI(t *testing.T) {
	accepted := []struct {
		name   string
		answer string
	}{
		{"y", "y\n"},
		{"yes in any case and spacing", " Yes \n"},
	}
	for _, tt := range accepted {
		t.Run(tt.name, func(t *testing.T) {
			dir, _ := newBackupProject(t)
			docker := &fakeDocker{}

			_, err := runCompose(t, docker, strings.NewReader(tt.answer), "backup", dir, filepath.Join(t.TempDir(), "kourou.tar"))

			if err != nil || !slices.ContainsFunc(docker.calls, func(c dockerCall) bool { return slices.Contains(c.args, "stop") }) {
				t.Fatalf("error = %v, docker calls = %q, want a backup with the services API stopped", err, docker.calls)
			}
		})
	}
	refused := []struct {
		name   string
		answer string
	}{
		{"no", "n\n"},
		{"no answer, as without a terminal", ""},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			dir, _ := newBackupProject(t)
			docker := &fakeDocker{}
			archive := filepath.Join(t.TempDir(), "kourou.tar")

			_, err := runCompose(t, docker, strings.NewReader(tt.answer), "backup", dir, archive)

			if err == nil || !strings.Contains(err.Error(), "pass --yes") {
				t.Fatalf("error = %v, want a refusal naming --yes", err)
			}
			if len(docker.calls) != 0 {
				t.Fatalf("docker calls = %q, want none", docker.calls)
			}
			if _, err := os.Stat(archive); !os.IsNotExist(err) {
				t.Fatalf("archive written despite the refusal: %v", err)
			}
		})
	}
}

func TestAFailedComposeBackupStartsTheServicesAPIAgainAndLeavesNoArchive(t *testing.T) {
	tests := []struct {
		name    string
		docker  *fakeDocker
		project func(dir string) error
	}{
		{"stop fails", &fakeDocker{stopError: errors.New("killed")}, nil},
		{"dump fails", &fakeDocker{dumpError: errors.New("postgres down")}, nil},
		{"copying OpenBao fails once stopped", &fakeDocker{config: encryptedProject, copyError: errors.New("disk full"), copies: 1}, func(dir string) error { return writeSettings(dir, backupTokenKey+"=s.backup") }},
		{"a link in the project", &fakeDocker{}, func(dir string) error { return os.Symlink("/mnt/storage", filepath.Join(dir, "storage", "link")) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, _ := newBackupProject(t)
			if tt.project != nil {
				if err := tt.project(dir); err != nil {
					t.Fatal(err)
				}
			}
			archive := filepath.Join(t.TempDir(), "kourou.tar")
			if _, err := runCompose(t, tt.docker, nil, "backup", "--yes", dir, archive); err == nil {
				t.Fatal("want the backup to fail")
			}
			if last := tt.docker.calls[len(tt.docker.calls)-1]; !reflect.DeepEqual(last, composeCall(dir, "", "start", "api")) {
				t.Fatalf("last docker call = %q, want the services API started again", last)
			}
			if _, err := os.Stat(archive); !os.IsNotExist(err) {
				t.Fatalf("partial archive left behind: %v", err)
			}
		})
	}
}

func TestComposeBackupRefusesAReleaseThatCannotRestoreItsRoles(t *testing.T) {
	dir, _ := newBackupProject(t)
	docker := &fakeDocker{rolesError: errors.New(`unknown command "roles"`)}
	archive := filepath.Join(t.TempDir(), "kourou.tar")
	if _, err := runCompose(t, docker, nil, "backup", "--yes", dir, archive); err == nil {
		t.Fatal("want a refusal")
	}
	if want := []dockerCall{composeCall(dir, "", "run", "--rm", "migrate", "migrate", "roles")}; !reflect.DeepEqual(docker.calls, want) {
		t.Fatalf("docker calls = %q, want %q", docker.calls, want)
	}
	if _, err := os.Stat(archive); !os.IsNotExist(err) {
		t.Fatalf("archive written despite the refusal: %v", err)
	}
}

func TestComposeBackupKeepsItsArchiveWhenOnlyRestartingTheServicesAPIFails(t *testing.T) {
	dir, files := newBackupProject(t)
	archive := filepath.Join(t.TempDir(), "kourou.tar")
	if _, err := runCompose(t, &fakeDocker{startError: errors.New("port taken")}, nil, "backup", "--yes", dir, archive); err == nil {
		t.Fatal("want the restart's error")
	}
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	files[dumpName] = "DUMP"
	if got := archivedFiles(t, string(data)); !reflect.DeepEqual(got, files) {
		t.Fatalf("archive = %q, want %q", got, files)
	}
}

func TestComposeBackupLeavesItsOwnFilesOutOfTheArchive(t *testing.T) {
	dir, files := newBackupProject(t)
	for _, leftover := range []string{".kourou-killed.dump", ".kourou-killed.snap", "kourou-openbao.snap"} {
		if err := os.WriteFile(filepath.Join(dir, leftover), []byte("OLD"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	archive := filepath.Join(dir, "kourou.tar")
	if _, err := runCompose(t, &fakeDocker{}, nil, "backup", "--yes", dir, archive); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	files[dumpName] = "DUMP"
	if got := archivedFiles(t, string(data)); !reflect.DeepEqual(got, files) {
		t.Fatalf("archive = %q, want %q", got, files)
	}
}

func TestComposeBackupRefusesToOverwriteAnArchive(t *testing.T) {
	dir, _ := newBackupProject(t)
	archive := filepath.Join(t.TempDir(), "kourou.tar")
	if err := os.WriteFile(archive, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runCompose(t, &fakeDocker{}, nil, "backup", "--yes", dir, archive); err == nil {
		t.Fatal("want a refusal")
	}
	if data, err := os.ReadFile(archive); err != nil || string(data) != "old" {
		t.Fatalf("archive = %q, %v, want the old one untouched", data, err)
	}
}

func TestComposeRestoreBringsBackTheProjectAndTheDatabase(t *testing.T) {
	source, files := newBackupProject(t)
	archive, err := runCompose(t, &fakeDocker{}, nil, "backup", "--yes", source, "-")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "kourou")
	docker := &fakeDocker{}
	if _, err := runCompose(t, docker, strings.NewReader(archive), "restore", dir, "-"); err != nil {
		t.Fatal(err)
	}
	wantCalls := []dockerCall{
		{"docker", []string{"volume", "ls", "-q"}, ""},
		composeCall(dir, "", "config", "--format", "json"),
		composeCall(dir, "", "run", "--rm", "migrate", "migrate", "roles"),
		composeCall(dir, "DUMP", "exec", "-T", "postgres", "pg_restore", "-U", "kourou", "-d", "kourou", "--exit-on-error"),
		ownCall(dir),
		composeCall(dir, "", "run", "--rm", "migrate"),
		composeCall(dir, "", "up", "-d"),
		answerCall(dir, "http://api:3100/healthz"),
		answerCall(dir, "http://devices:3101/healthz"),
	}
	if !reflect.DeepEqual(docker.calls, wantCalls) {
		t.Fatalf("docker calls = %q, want %q", docker.calls, wantCalls)
	}
	restored := map[string]string{}
	for name := range files {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		restored[name] = string(data)
	}
	if !reflect.DeepEqual(restored, files) {
		t.Fatalf("restored files = %q, want %q", restored, files)
	}
	for name, mode := range map[string]os.FileMode{".": 0o700, "secrets/link-signing.key": 0o600} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != mode {
			t.Fatalf("restored %s = %v, %v, want mode %v", name, info, err, mode)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, dumpName)); !os.IsNotExist(err) {
		t.Fatalf("dump left in the project: %v", err)
	}
}

func TestComposeRestoreRefusesAHostThatHoldsAnInstall(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "kourou")
	if _, err := runCompose(t, &fakeDocker{volumeExists: true}, strings.NewReader(""), "restore", dir, "-"); err == nil {
		t.Fatal("want a refusal while the kourou_postgres volume exists")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("project written despite the refusal: %v", err)
	}
}

func TestComposeRestoreRefusesAnArchiveItCannotTrust(t *testing.T) {
	tests := []struct {
		name string
		h    tar.Header
	}{
		{"parent path", tar.Header{Name: "../escape", Typeflag: tar.TypeReg, Mode: 0o600}},
		{"absolute path", tar.Header{Name: "/etc/escape", Typeflag: tar.TypeReg, Mode: 0o600}},
		{"symlink", tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc", Mode: 0o777}},
		{"no dump at its end", tar.Header{Name: composeName, Typeflag: tar.TypeReg, Mode: 0o600}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var archive bytes.Buffer
			w := tar.NewWriter(&archive)
			if err := w.WriteHeader(&tt.h); err != nil {
				t.Fatal(err)
			}
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(t.TempDir(), "kourou")
			docker := &fakeDocker{}
			if _, err := runCompose(t, docker, &archive, "restore", dir, "-"); err == nil {
				t.Fatal("want a refusal")
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("partial project left behind: %v", err)
			}
			if len(docker.calls) != 1 {
				t.Fatalf("docker ran after the refusal: %q", docker.calls)
			}
		})
	}
}
