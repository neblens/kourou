package fs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"go.opentelemetry.io/otel/log/noop"

	"github.com/neblens/kourou/core/domain/model"
)

const key = "orgs/acme/versions/v1/build/object"

func openDir(t *testing.T, path string) *Dir {
	t.Helper()
	dir, err := Open(context.Background(), noop.NewLoggerProvider(), path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return dir
}

func createUpload(t *testing.T, dir *Dir) string {
	t.Helper()
	id, err := dir.CreateUpload(context.Background(), key)
	if err != nil {
		t.Fatalf("create upload: %v", err)
	}
	return id
}

func putPart(t *testing.T, dir *Dir, id string, part int, data []byte) string {
	t.Helper()
	etag, err := dir.PutPart(context.Background(), key, id, part, bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("put part %d: %v", part, err)
	}
	return etag
}

func TestOpenRefusesAStoragePathThatIsNotAnExistingDirectory(t *testing.T) {
	parent := t.TempDir()
	file := filepath.Join(parent, "file")
	if err := os.WriteFile(file, nil, filePerm); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		path string
	}{
		{"missing", filepath.Join(parent, "missing")},
		{"file", file},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Open(context.Background(), noop.NewLoggerProvider(), tt.path)

			want := `storage directory "` + tt.path + `" does not exist: create it before starting the services API`
			if err == nil || err.Error() != want {
				t.Fatalf("error = %v, want %q", err, want)
			}
			if info, err := os.Stat(tt.path); err == nil && info.IsDir() {
				t.Fatalf("%s is a directory after Open, want it left as it was", tt.path)
			}
		})
	}
}

func TestOpenRefusesAnUnwritableStorageDirectoryAndCreatesNothing(t *testing.T) {
	path := t.TempDir()
	trash := filepath.Join(path, trashDir)
	if err := os.Mkdir(trash, dirPerm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, dirPerm) })

	_, err := Open(context.Background(), noop.NewLoggerProvider(), path)

	if want := `storage directory "` + path + `" is not writable`; err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("error = %v, want it to start with %q", err, want)
	}
	if entries, err := os.ReadDir(path); err != nil || len(entries) != 1 || entries[0].Name() != trashDir {
		t.Fatalf("directory entries = %v (%v), want only %s", entries, err, trashDir)
	}
}

func TestATwoPartUploadRoundTrips(t *testing.T) {
	ctx := context.Background()
	dir := openDir(t, t.TempDir())
	id := createUpload(t, dir)
	first, second := []byte("first part "), []byte("second part")
	etags := []string{putPart(t, dir, id, 1, first), putPart(t, dir, id, 2, second)}

	if err := dir.CompleteUpload(ctx, key, id, etags); err != nil {
		t.Fatalf("complete upload: %v", err)
	}
	body, err := dir.Get(ctx, key, 0)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer func() { _ = body.Close() }()
	got, err := io.ReadAll(body)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if want := append(first, second...); !bytes.Equal(got, want) {
		t.Fatalf("body = %q, want %q", got, want)
	}
}

func TestGettingFromAnOffsetReadsTheObjectsTail(t *testing.T) {
	ctx := context.Background()
	dir := openDir(t, t.TempDir())
	id := createUpload(t, dir)
	if err := dir.CompleteUpload(ctx, key, id, []string{putPart(t, dir, id, 1, []byte("head tail"))}); err != nil {
		t.Fatalf("complete upload: %v", err)
	}

	body, err := dir.Get(ctx, key, 5)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer func() { _ = body.Close() }()
	got, err := io.ReadAll(body)

	if err != nil || string(got) != "tail" {
		t.Fatalf("body = %q (err %v), want %q", got, err, "tail")
	}
}

func TestCompletingWithAWrongETagIsRefusedAsDamaged(t *testing.T) {
	dir := openDir(t, t.TempDir())
	id := createUpload(t, dir)
	putPart(t, dir, id, 1, []byte("part"))

	err := dir.CompleteUpload(context.Background(), key, id, []string{"wrong"})

	if !errors.Is(err, model.ErrChecksumMismatch) {
		t.Fatalf("error = %v, want %v", err, model.ErrChecksumMismatch)
	}
}

func TestAnAbortedUploadIsGone(t *testing.T) {
	cases := []struct {
		name string
		call func(dir *Dir, id string) error
	}{
		{"put part", func(dir *Dir, id string) error {
			_, err := dir.PutPart(context.Background(), key, id, 1, bytes.NewReader([]byte("part")), 4)
			return err
		}},
		{"complete upload", func(dir *Dir, id string) error {
			return dir.CompleteUpload(context.Background(), key, id, nil)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := openDir(t, t.TempDir())
			id := createUpload(t, dir)
			if err := dir.AbortUpload(context.Background(), key, id); err != nil {
				t.Fatalf("abort: %v", err)
			}

			err := c.call(dir, id)

			if !errors.Is(err, model.ErrUploadGone) {
				t.Fatalf("error = %v, want %v", err, model.ErrUploadGone)
			}
		})
	}
}

type abortOnFirstCheck struct {
	context.Context
	abort func()
}

func (c abortOnFirstCheck) Err() error {
	c.abort()
	return c.Context.Err()
}

func TestAnUploadAbortedWhileCompletingIsNeverPublished(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	dir := openDir(t, path)
	id := createUpload(t, dir)
	etag := putPart(t, dir, id, 1, []byte("part"))
	abort := sync.OnceFunc(func() {
		if err := dir.AbortUpload(ctx, key, id); err != nil {
			t.Errorf("abort: %v", err)
		}
	})

	err := dir.CompleteUpload(abortOnFirstCheck{ctx, abort}, key, id, []string{etag})

	if !errors.Is(err, model.ErrUploadGone) {
		t.Fatalf("error = %v, want %v", err, model.ErrUploadGone)
	}
	if _, err := dir.Get(ctx, key, 0); !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("get = %v, want %v", err, model.ErrNotFound)
	}
	leftovers, err := os.ReadDir(filepath.Join(path, objectsDir, filepath.Dir(key)))
	if err != nil || len(leftovers) != 0 {
		t.Fatalf("object directory = %v (%v), want it empty", leftovers, err)
	}
}

func TestGettingAMissingKeyIsNotFound(t *testing.T) {
	_, err := openDir(t, t.TempDir()).Get(context.Background(), key, 0)

	if !errors.Is(err, model.ErrNotFound) {
		t.Fatalf("error = %v, want %v", err, model.ErrNotFound)
	}
}

func TestRemovingWhatIsAlreadyGoneIsNotAnError(t *testing.T) {
	cases := []struct {
		name string
		call func(t *testing.T, dir *Dir) error
	}{
		{"abort twice", func(t *testing.T, dir *Dir) error {
			id := createUpload(t, dir)
			if err := dir.AbortUpload(context.Background(), key, id); err != nil {
				return err
			}
			return dir.AbortUpload(context.Background(), key, id)
		}},
		{"delete a missing key", func(_ *testing.T, dir *Dir) error {
			return dir.Delete(context.Background(), key)
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if err := c.call(t, openDir(t, t.TempDir())); err != nil {
				t.Fatalf("error = %v, want nil", err)
			}
		})
	}
}

func TestAKeyContainingDotDotIsRefused(t *testing.T) {
	dir := openDir(t, t.TempDir())
	id := createUpload(t, dir)
	etag := putPart(t, dir, id, 1, []byte("part"))

	err := dir.CompleteUpload(context.Background(), "../escaped", id, []string{etag})

	if err == nil {
		t.Fatal("error = nil, want a refusal")
	}
	if _, err := dir.root.Stat("escaped"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stat escaped = %v, want it absent", err)
	}
}

func TestACanceledPartStops(t *testing.T) {
	dir := openDir(t, t.TempDir())
	id := createUpload(t, dir)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := dir.PutPart(ctx, key, id, 1, bytes.NewReader([]byte("part")), 4)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want %v", err, context.Canceled)
	}
}

func TestAStoredObjectIsReadableOnlyByItsOwner(t *testing.T) {
	root := filepath.Join(t.TempDir(), "storage")
	if err := os.Mkdir(root, dirPerm); err != nil {
		t.Fatal(err)
	}
	dir := openDir(t, root)
	id := createUpload(t, dir)
	etag := putPart(t, dir, id, 1, []byte("part"))
	if err := dir.CompleteUpload(context.Background(), key, id, []string{etag}); err != nil {
		t.Fatalf("complete upload: %v", err)
	}

	err := filepath.WalkDir(root, func(path string, _ os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			t.Errorf("%s mode = %o, want no group or other access", path, perm)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk: %v", err)
	}
}

func TestAReadOnlyOpenServesAnUnwritableDirectoryAndLeavesTheTrashAlone(t *testing.T) {
	ctx := context.Background()
	path := t.TempDir()
	writer := openDir(t, path)
	id := createUpload(t, writer)
	if err := writer.CompleteUpload(ctx, key, id, []string{putPart(t, writer, id, 1, []byte("weights"))}); err != nil {
		t.Fatal(err)
	}
	leftover := filepath.Join(path, trashDir, "upload-being-discarded")
	if err := os.WriteFile(leftover, []byte("part"), filePerm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, dirPerm) })

	reader, err := OpenReadOnly(noop.NewLoggerProvider(), path)
	if err != nil {
		t.Fatalf("open read-only: %v", err)
	}
	body, err := reader.Get(ctx, key, 0)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer func() { _ = body.Close() }()
	got, err := io.ReadAll(body)
	if err != nil || string(got) != "weights" {
		t.Fatalf("body = %q (%v), want %q", got, err, "weights")
	}
	if _, err := os.Stat(leftover); err != nil {
		t.Fatalf("trash content = %v, want it untouched", err)
	}
}
