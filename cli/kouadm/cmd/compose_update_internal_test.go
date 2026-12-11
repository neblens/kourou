package cmd

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestARefusedEnvReplacementRestoresTheOldComposeFile(t *testing.T) {
	dir := t.TempDir()
	composePath, envPath := filepath.Join(dir, composeName), filepath.Join(dir, envName)
	old := []byte("services: {}\n")
	if err := os.WriteFile(composePath, old, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(envPath, "busy"), 0o700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(composePath)
	if err != nil {
		t.Fatal(err)
	}

	err = rewritePair(rewrite{composePath, info, composeFile}, rewrite{envPath, info, []byte("KOUROU_VERSION=v1.3.0\n")}, old)

	if err == nil || !strings.Contains(err.Error(), composePath+" restored") {
		t.Fatalf("error = %v, want it to say %s was restored", err, composePath)
	}
	if got, err := os.ReadFile(composePath); err != nil || string(got) != string(old) {
		t.Fatalf("compose.yaml = %q, %v, want %q restored", got, err, old)
	}
	entries, _ := os.ReadDir(dir)
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if want := []string{envName, composeName}; !slices.Equal(names, want) {
		t.Fatalf("project holds %v, want %v with no temp file left", names, want)
	}
}
