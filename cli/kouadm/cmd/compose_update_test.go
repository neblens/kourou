package cmd_test

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/neblens/kourou/cli/kouadm/cmd"
)

const (
	nextRelease  = "v1.3.0"
	requiredVars = "POSTGRES_PASSWORD=secret\nAPI_DB_PASSWORD=api\nDEVICES_DB_PASSWORD=devices\nADMIN_DB_PASSWORD=admin\nDEVICES_URL=http://localhost:3101\n"
)

func update(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var stdout bytes.Buffer
	err := cmd.Run(t.Context(), append([]string{"compose", "update"}, args...), t.TempDir(), &stdout, io.Discard)
	return stdout.String(), err
}

func oldInstall(t *testing.T, dir, env string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".env")
	if err := os.WriteFile(path, []byte(env), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
}

func TestComposeUpdateWritesTheEmbeddedComposeFileAndSetsOnlyTheVersionInEnv(t *testing.T) {
	tests := []struct {
		name string
		env  string
		want string
	}{
		{"version line replaced", "# kept\nKOUROU_VERSION=v1.2.0\n" + requiredVars, "# kept\nKOUROU_VERSION=v1.3.0\n" + requiredVars},
		{"missing version line appended", requiredVars + "# kept\n", requiredVars + "# kept\nKOUROU_VERSION=v1.3.0\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "kourou")
			oldInstall(t, dir, tt.env)

			if _, err := update(t, dir, "--version", nextRelease); err != nil {
				t.Fatalf("compose update: %v", err)
			}

			want, _ := os.ReadFile("compose.yaml")
			if got, err := os.ReadFile(filepath.Join(dir, "compose.yaml")); err != nil || !bytes.Equal(got, want) {
				t.Fatalf("compose.yaml = %v, want the embedded compose file", err)
			}
			env, err := os.ReadFile(filepath.Join(dir, ".env"))
			if err != nil || string(env) != tt.want {
				t.Fatalf(".env = %q, %v, want %q", env, err, tt.want)
			}
			if info, err := os.Stat(filepath.Join(dir, ".env")); err != nil {
				t.Fatal(err)
			} else if info.Mode().Perm() != 0o640 {
				t.Fatalf(".env mode = %v, want 0640 kept", info.Mode().Perm())
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 2 {
				t.Fatalf("project holds %d entries, want compose.yaml and .env only", len(entries))
			}
		})
	}
}

func TestComposeUpdatePrintsTheNextStepsAndSaysWhenTheNextUpSetsOpenBaoUp(t *testing.T) {
	tests := []struct{ name, keyService, step string }{
		{"no key service", "", "    from a terminal, since it sets OpenBao up and shows its two keys once\n"},
		{"a key service", "API_MASTER_KEY_DRIVER=transit\n", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "kourou")
			oldInstall(t, dir, "KOUROU_VERSION=v1.2.0\n"+requiredVars+tt.keyService)

			out, err := update(t, dir, "--version", nextRelease)

			want := fmt.Sprintf("Compose project %s updated to Kourou %s.\nNext:\n  cd %[1]s\n  kouadm compose down .\n  kouadm compose up .\n%[3]s", dir, nextRelease, tt.step)
			if err != nil || out != want {
				t.Fatalf("output = %q, %v, want %q", out, err, want)
			}
		})
	}
}

func TestRejectedComposeUpdateNamesTheProblemAndChangesNothing(t *testing.T) {
	root := t.TempDir()
	env := "KOUROU_VERSION=v1.2.0\n" + requiredVars
	valid, noCompose, noEnv, envLink, envDir, unset := filepath.Join(root, "valid"), filepath.Join(root, "no-compose"), filepath.Join(root, "no-env"), filepath.Join(root, "env-link"), filepath.Join(root, "env-dir"), filepath.Join(root, "unset")
	for _, dir := range []string{valid, noCompose, noEnv, envLink, envDir} {
		oldInstall(t, dir, env)
	}
	oldInstall(t, unset, "KOUROU_VERSION=v1.2.0\nPOSTGRES_PASSWORD=secret\n# API_DB_PASSWORD=api\nDEVICES_DB_PASSWORD=devices\nADMIN_DB_PASSWORD=admin\n")
	if err := os.Remove(filepath.Join(noCompose, "compose.yaml")); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{noEnv, envLink, envDir} {
		if err := os.Remove(filepath.Join(dir, ".env")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(valid, ".env"), filepath.Join(envLink, ".env")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(envDir, ".env"), 0o700); err != nil {
		t.Fatal(err)
	}
	before := tree(t, root)
	notInstall := " is not a Compose install from kouadm compose init"
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"missing compose.yaml", []string{noCompose, "--version", nextRelease}, noCompose + notInstall},
		{"missing .env", []string{noEnv, "--version", nextRelease}, noEnv + notInstall},
		{".env a symlink", []string{envLink, "--version", nextRelease}, envLink + notInstall},
		{".env a directory", []string{envDir, "--version", nextRelease}, envDir + notInstall},
		{"no release version", []string{valid}, "pass --version"},
		{"invalid version", []string{valid, "--version", "v1/2"}, `--version "v1/2" is not an image tag`},
		{"required variables unset", []string{unset, "--version", nextRelease}, filepath.Join(unset, ".env") + " lacks API_DB_PASSWORD, DEVICES_URL, which this release's Compose file requires"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := update(t, tt.args...)

			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error = %v, want it to name %q", err, tt.want)
			}
			if after := tree(t, root); !reflect.DeepEqual(after, before) {
				t.Fatalf("files = %v, want %v unchanged", slices.Sorted(maps.Keys(after)), slices.Sorted(maps.Keys(before)))
			}
		})
	}
}
