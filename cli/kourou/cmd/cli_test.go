package cmd_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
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

const mib = 1 << 20

func recordingChunks(t *testing.T, chunks *[]string) http.HandlerFunc {
	var mu sync.Mutex
	return func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		link := `"id":"` + buildID + `","url":"/file","expires_at":"2100-01-01T00:00:00Z"`
		switch r.Method {
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, "{"+link+"}")
		case http.MethodGet:
			_, _ = io.WriteString(w, `{"state":"uploading","received":0,`+link+"}")
		case http.MethodPut:
			*chunks = append(*chunks, r.Header.Get("Content-Range"))
			var start, end, total int
			if _, err := fmt.Sscanf(r.Header.Get("Content-Range"), "bytes %d-%d/%d", &start, &end, &total); err != nil {
				t.Error(err)
			}
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				t.Error(err)
			}
			if end+1 == total {
				w.WriteHeader(http.StatusCreated)
				_, _ = io.WriteString(w, "{}")
				return
			}
			w.Header().Set("Range", fmt.Sprintf("bytes=0-%d", end))
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

func sparseFile(t *testing.T, size int64) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "model.bin")
	f, err := os.Create(path)
	if err == nil {
		err = errors.Join(f.Truncate(size), f.Close())
	}
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestChunkSizeReachesTheUploadAndTheResume(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"upload", []string{"builds", "upload", "--chunk-size", "32MiB", buildID, buildID, "onnxruntime"}},
		{"resume", []string{"builds", "resume", "--chunk-size", "32MiB", buildID, buildID, buildID}},
	}
	want := []string{"bytes 0-33554431/34603008", "bytes 33554432-34603007/34603008"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var chunks []string
			home := newHome(t, "main", recordingChunks(t, &chunks))

			err := cmd.Run(t.Context(), append(tt.args, sparseFile(t, 33*mib)), home, nil, io.Discard, io.Discard)

			if err != nil || !reflect.DeepEqual(chunks, want) {
				t.Fatalf("err = %v, chunks sent %q, want none and %q", err, chunks, want)
			}
		})
	}
}

func TestChunkSizeOutsideTheFourSizesIsRefusedBeforeAnyRequest(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"upload in 100MiB", []string{"builds", "upload", "--chunk-size", "100MiB", buildID, buildID, "onnxruntime"}},
		{"resume in 512MiB", []string{"builds", "resume", "--chunk-size", "512MiB", buildID, buildID, buildID}},
		{"upload in 0", []string{"builds", "upload", "--chunk-size", "0", buildID, buildID, "onnxruntime"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			home := newHome(t, "main", func(http.ResponseWriter, *http.Request) { requests.Add(1) })

			err := cmd.Run(t.Context(), append(tt.args, sparseFile(t, 3)), home, nil, io.Discard, io.Discard)

			if err == nil || !strings.Contains(err.Error(), "--chunk-size") || requests.Load() != 0 {
				t.Fatalf("err = %v after %d requests, want one naming --chunk-size and none", err, requests.Load())
			}
		})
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
		_, _ = io.WriteString(w, `{"error":"upload canceled"}`)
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
		{"canceled", []string{"builds", "resume", buildID, buildID, buildID, file}, ""},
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

func TestProfilesAddStopsWaitingForTheKeyWhenCanceled(t *testing.T) {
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

func TestVersionOfABuildFromSourceIsDev(t *testing.T) {
	var stdout bytes.Buffer

	err := cmd.Run(t.Context(), []string{"--version"}, t.TempDir(), strings.NewReader(""), &stdout, io.Discard)

	if err != nil || stdout.String() != "kourou version dev\n" {
		t.Fatalf("output = %q, err = %v, want %q", stdout.String(), err, "kourou version dev\n")
	}
}
