package cmd_test

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/neblens/kourou/cli/kourou/cmd"
)

func TestHomeFlagOverridesTheEnvironmentForReadingAndWritingProfiles(t *testing.T) {
	var requests atomic.Int32
	home := newHome(t, "main", func(http.ResponseWriter, *http.Request) { requests.Add(1) })
	env, written := t.TempDir(), t.TempDir()
	key := strings.NewReader("kou_" + strings.Repeat("1", 64) + "\n")

	_ = cmd.Run(t.Context(), []string{"--home", home, "storage"}, env, nil, io.Discard, io.Discard)
	added := cmd.Run(t.Context(), []string{"--home", written, "profiles", "add", "ci", "https://kourou.example"}, env, key, io.Discard, io.Discard)
	used := cmd.Run(t.Context(), []string{"--home", written, "profiles", "use", "ci"}, env, nil, io.Discard, io.Discard)

	defaultProfile, err := os.ReadFile(filepath.Join(written, "_default"))
	if requests.Load() != 1 || added != nil || used != nil || err != nil || string(defaultProfile) != "ci\n" {
		t.Fatalf("requests = %d, add = %v, use = %v, _default = %q (%v), want the --home profile read, then ci added and made the default there", requests.Load(), added, used, defaultProfile, err)
	}
	if left, _ := os.ReadDir(env); len(left) != 0 {
		t.Fatalf("environment home holds %v, want it untouched", left)
	}
}

func TestEmptyHomeFlagIsRefused(t *testing.T) {
	err := cmd.Run(t.Context(), []string{"--home", "", "profiles", "use", "ci"}, t.TempDir(), nil, io.Discard, io.Discard)

	if err == nil || err.Error() != "--home: empty" {
		t.Fatalf("error = %v, want --home: empty", err)
	}
}
