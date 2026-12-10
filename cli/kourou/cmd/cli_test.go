package cmd_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/neblens/kourou/cli/kourou/cmd"
)

const buildID = "0195f3a1-7c2e-7d4b-9a8e-1f2d3c4b5a69"

func newHome(t *testing.T, profile string, handler http.HandlerFunc) string {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	home := t.TempDir()
	if err := os.Mkdir(filepath.Join(home, profile), 0o700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"_default": profile, profile + "/url": server.URL, profile + "/key": "kou_" + strings.Repeat("0", 64)}
	for file, value := range files {
		if err := os.WriteFile(filepath.Join(home, file), []byte(value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return home
}

func servingLink(file http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"url":"http://`+r.Host+`/file","expires_at":"2100-01-01T00:00:00Z"}`)
			return
		}
		file(w, r)
	}
}

func TestDamagedDownloadFailsAndLeavesNoFile(t *testing.T) {
	home := newHome(t, "main", servingLink(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Kourou-Sha256", strings.Repeat("0", 64))
		_, _ = io.WriteString(w, "weights")
	}))
	dir := t.TempDir()

	err := cmd.Run(t.Context(), []string{"builds", "download", buildID, buildID, buildID, filepath.Join(dir, "build.bin")}, home, nil, io.Discard, io.Discard)

	left, readErr := os.ReadDir(dir)
	if err == nil || readErr != nil || len(left) != 0 {
		t.Fatalf("err = %v, folder holds %v (err %v), want an error and no file", err, left, readErr)
	}
}

func TestDownloadRefusesAnExistingFileBeforeRequestingIt(t *testing.T) {
	var requests atomic.Int32
	home := newHome(t, "main", func(http.ResponseWriter, *http.Request) { requests.Add(1) })
	dest := filepath.Join(t.TempDir(), "build.bin")
	if err := os.WriteFile(dest, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := cmd.Run(t.Context(), []string{"builds", "download", buildID, buildID, buildID, dest}, home, nil, io.Discard, io.Discard)

	kept, readErr := os.ReadFile(dest)
	if !errors.Is(err, os.ErrExist) || string(kept) != "kept" || readErr != nil || requests.Load() != 0 {
		t.Fatalf("err = %v, file %q (err %v), %d requests, want an exists error, the file untouched and no request", err, kept, readErr, requests.Load())
	}
}

func TestDownloadNeverReplacesAFileCreatedWhileItRuns(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "build.bin")
	home := newHome(t, "main", servingLink(func(w http.ResponseWriter, _ *http.Request) {
		if err := os.WriteFile(dest, []byte("kept"), 0o600); err != nil {
			t.Error(err)
		}
		w.Header().Set("Kourou-Sha256", "9a129038d9a00aed0cf6a7ea059ca50a813449061ab87848cf1a13eafdf33b2c")
		_, _ = io.WriteString(w, "weights")
	}))

	err := cmd.Run(t.Context(), []string{"builds", "download", buildID, buildID, buildID, dest}, home, nil, io.Discard, io.Discard)

	kept, readErr := os.ReadFile(dest)
	left, _ := os.ReadDir(filepath.Dir(dest))
	if !errors.Is(err, os.ErrExist) || string(kept) != "kept" || readErr != nil || len(left) != 1 {
		t.Fatalf("err = %v, file %q (err %v), folder %v, want an exists error, the file untouched and no temporary file", err, kept, readErr, left)
	}
}

func TestCutUploadNamesShellQuotedCommandsUnlessTheBuildIsGone(t *testing.T) {
	home := newHome(t, "ci prod", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"error":"build underway","build_id":"`+buildID+`"}`)
			return
		}
		w.WriteHeader(http.StatusGone)
		_, _ = io.WriteString(w, `{"error":"upload cancelled"}`)
	})
	t.Chdir(t.TempDir())
	file, _ := filepath.Abs("my model.bin")
	for _, name := range []string{file, "-model.bin"} {
		if err := os.WriteFile(name, []byte("weights"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ids := buildID + " " + buildID
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"underway", []string{"builds", "upload", buildID, buildID, "onnxruntime", file}, "Resume with: kourou --profile 'ci prod' builds resume " + ids + " " + buildID + " '" + file + "'\nCancel with: kourou --profile 'ci prod' builds cancel " + ids + " " + buildID + "\n"},
		{"file starting with a dash", []string{"builds", "upload", buildID, buildID, "onnxruntime", "--", "-model.bin"}, "Resume with: kourou --profile 'ci prod' builds resume " + ids + " " + buildID + " ./-model.bin\nCancel with: kourou --profile 'ci prod' builds cancel " + ids + " " + buildID + "\n"},
		{"cancelled", []string{"builds", "resume", buildID, buildID, buildID, file}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			err := cmd.Run(t.Context(), append([]string{"--profile", "ci prod"}, tt.args...), home, nil, io.Discard, &stderr)

			if err == nil || stderr.String() != tt.want {
				t.Fatalf("err = %v, stderr %q, want an error and stderr %q", err, stderr.String(), tt.want)
			}
		})
	}
}

func TestProfilesAddStopsWaitingForTheKeyWhenCancelled(t *testing.T) {
	home := t.TempDir()
	stdin, writer := io.Pipe()
	t.Cleanup(func() { _ = writer.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := cmd.Run(ctx, []string{"profiles", "add", "ci", "https://kourou.example"}, home, stdin, io.Discard, io.Discard)

	left, readErr := os.ReadDir(home)
	_, writeErr := io.WriteString(writer, "kou_late\n")
	if !errors.Is(err, context.Canceled) || readErr != nil || len(left) != 0 || !errors.Is(writeErr, io.ErrClosedPipe) {
		t.Fatalf("err = %v, home holds %v (err %v), late write %v, want context.Canceled, no file and stdin no longer read", err, left, readErr, writeErr)
	}
}
