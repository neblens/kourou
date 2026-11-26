package model

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
)

const jobID = "job"

var errStorage = errors.New("storage unreachable")

type storedArchive struct {
	Storage
	archive []byte
}

func (s storedArchive) Get(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(s.archive)), nil
}

type unreadableStorage struct{ Storage }

func (unreadableStorage) Get(context.Context, string) (io.ReadCloser, error) {
	return io.NopCloser(iotest.ErrReader(errStorage)), nil
}

type runnerFunc func(job string) error

func (f runnerFunc) Run(_ context.Context, job string, _ Limits) error {
	return f(job)
}

func writeVerdict(t *testing.T, jobs, job, verdict string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(jobs, job, "out", "verdict.json"), []byte(verdict), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRunnerReadsTheArchiveAndItsVerdictIsRecordedThenTheJobDirectoryIsRemoved(t *testing.T) {
	jobs := t.TempDir()
	archive := []byte("archive bytes")
	runner := runnerFunc(func(job string) error {
		if got, err := os.ReadFile(filepath.Join(jobs, job, "in", "archive")); err != nil || !bytes.Equal(got, archive) {
			t.Errorf("in/archive = %q (%v), want %q", got, err, archive)
		}
		writeVerdict(t, jobs, job, `{"state":"accepted"}`)
		return nil
	})

	got, err := check(context.Background(), storedArchive{archive: archive}, runner, jobs, jobID, "key")

	if want := (Check{State: CheckAccepted}); err != nil || got != want {
		t.Fatalf("check = %+v (%v), want %+v", got, err, want)
	}
	if _, err := os.Lstat(filepath.Join(jobs, jobID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("job directory after the check: %v, want it removed", err)
	}
}

func TestRunnerInputAndOutputAreOpenToAnyUserWhateverTheWorkerUmask(t *testing.T) {
	defer syscall.Umask(syscall.Umask(0o077))
	jobs := t.TempDir()
	runner := runnerFunc(func(job string) error {
		got := map[string]os.FileMode{}
		for _, name := range []string{"in", "in/archive", "out"} {
			info, err := os.Stat(filepath.Join(jobs, job, name))
			if err != nil {
				return err
			}
			got[name] = info.Mode().Perm()
		}
		if want := map[string]os.FileMode{"in": 0o755, "in/archive": 0o644, "out": 0o777}; !reflect.DeepEqual(got, want) {
			t.Errorf("modes = %v, want %v", got, want)
		}
		return nil
	})

	if _, err := check(context.Background(), storedArchive{}, runner, jobs, jobID, "key"); err != nil {
		t.Fatalf("check = %v", err)
	}
}

func TestRunnerMadeDirectoriesWithoutWritePermissionAreRemovedWithTheJob(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores directory modes")
	}
	jobs := t.TempDir()
	runner := runnerFunc(func(job string) error {
		locked := filepath.Join(jobs, job, "out", "locked")
		deeper := filepath.Join(locked, "deeper")
		if err := os.MkdirAll(filepath.Join(deeper, "sealed"), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(deeper, "file"), nil, 0o644); err != nil {
			return err
		}
		for dir, mode := range map[string]os.FileMode{filepath.Join(deeper, "sealed"): 0, deeper: 0o500, locked: 0o500} {
			if err := os.Chmod(dir, mode); err != nil {
				return err
			}
		}
		return nil
	})

	if _, err := check(context.Background(), storedArchive{}, runner, jobs, jobID, "key"); err != nil {
		t.Fatalf("check = %v", err)
	}
	if _, err := os.Lstat(filepath.Join(jobs, jobID)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("job directory after the check: %v, want it removed", err)
	}
}

func TestVerdictThatIsNotARegularFileInOutIsRefusedAsInvalid(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "verdict.json")
	if err := os.WriteFile(outside, []byte(`{"state":"accepted"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name  string
		write func(t *testing.T, jobs, job string)
	}{
		{"missing", func(*testing.T, string, string) {}},
		{"symlink to a valid verdict outside out", func(t *testing.T, jobs, job string) {
			if err := os.Symlink(outside, filepath.Join(jobs, job, "out", "verdict.json")); err != nil {
				t.Fatal(err)
			}
		}},
		{"directory", func(t *testing.T, jobs, job string) {
			if err := os.Mkdir(filepath.Join(jobs, job, "out", "verdict.json"), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
		{"over 1 MiB", func(t *testing.T, jobs, job string) {
			writeVerdict(t, jobs, job, `{"state":"accepted"}`+strings.Repeat(" ", 1<<20))
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			jobs := t.TempDir()
			leftover := filepath.Join(jobs, jobID, "out")
			if err := os.MkdirAll(leftover, 0o755); err != nil {
				t.Fatal(err)
			}
			writeVerdict(t, jobs, jobID, `{"state":"accepted"}`)
			runner := runnerFunc(func(job string) error {
				tt.write(t, jobs, job)
				return nil
			})

			got, err := check(context.Background(), storedArchive{}, runner, jobs, jobID, "key")

			if want := refused(invalidResult); err != nil || !reflect.DeepEqual(got, want) {
				t.Fatalf("check = %+v (%v), want %+v", got, err, want)
			}
		})
	}
}

func TestArchiveCutOffByTheStorageIsRetriedAndNeverRun(t *testing.T) {
	ran := false
	runner := runnerFunc(func(string) error {
		ran = true
		return nil
	})

	_, err := check(context.Background(), unreadableStorage{}, runner, t.TempDir(), jobID, "key")

	if !errors.Is(err, errStorage) || ran {
		t.Fatalf("check = %v with the runner run %t, want the storage error to retry and no run", err, ran)
	}
}
