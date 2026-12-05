package local

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
)

const (
	probe = "testdata/probe.py"
	job   = "job"
)

func requirePython(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
}

func newJob(t *testing.T, archive []byte) string {
	t.Helper()
	jobs := t.TempDir()
	for _, dir := range []string{"in", "out"} {
		if err := os.MkdirAll(filepath.Join(jobs, job, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(jobs, job, "in", "archive"), archive, 0o644); err != nil {
		t.Fatal(err)
	}
	return jobs
}

func TestRunnerReadsItsArchiveInItsJobDirectoryWithNoSecret(t *testing.T) {
	requirePython(t)
	t.Setenv("S3_SECRET_ACCESS_KEY", "secret")
	archive := bytes.Repeat([]byte("archive bytes"), 100_000)
	jobs := newJob(t, archive)

	err := New(probe, jobs).Run(context.Background(), job, model.Limits{})

	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	out, err := os.ReadFile(filepath.Join(jobs, job, "out", "probe.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Env     []string
		Archive string
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("probe output %q: %v", out, err)
	}
	sum := sha256.Sum256(archive)
	if slices.Contains(got.Env, "S3_SECRET_ACCESS_KEY") || got.Archive != hex.EncodeToString(sum[:]) {
		t.Fatalf("probe = %+v, want no secret and the whole archive read from in", got)
	}
}

func TestStoppedRunnerIsARunnerFailure(t *testing.T) {
	requirePython(t)

	err := New(probe, newJob(t, []byte("exit"))).Run(context.Background(), job, model.Limits{})

	if want := "runner stopped with status 3"; !errors.Is(err, model.ErrRunnerFailed) || err.Error() != want {
		t.Fatalf("Run = %v, want runner failure %q", err, want)
	}
}

func TestInfrastructureFailureIsNotARunnerFailure(t *testing.T) {
	requirePython(t)
	tests := []struct {
		name     string
		noPython bool
		script   string
	}{
		{"python3 missing", true, probe},
		{"script missing", false, "testdata/missing.py"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.noPython {
				t.Setenv("PATH", t.TempDir())
			}

			err := New(tt.script, newJob(t, []byte("archive bytes"))).Run(context.Background(), job, model.Limits{})

			if err == nil || errors.Is(err, model.ErrRunnerFailed) {
				t.Fatalf("Run = %v, want an error that is not a runner failure", err)
			}
		})
	}
}

func TestRunPastItsDeadlineIsKilled(t *testing.T) {
	requirePython(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	jobs := newJob(t, []byte("sleep"))
	start := time.Now()

	err := New(probe, jobs).Run(ctx, job, model.Limits{})

	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 10*time.Second {
		t.Fatalf("Run = %v after %v, want the deadline exceeded at once", err, time.Since(start))
	}
}

func TestRunnerStartsPythonByItsAbsolutePathSoAVenvIsFound(t *testing.T) {
	requirePython(t)
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(t.TempDir(), "executable.py")
	if err := os.WriteFile(script, []byte("import pathlib, sys\npathlib.Path(sys.argv[2], 'executable').write_text(sys.executable)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	jobs := newJob(t, []byte("archive bytes"))

	if err := New(script, jobs).Run(context.Background(), job, model.Limits{}); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(jobs, job, "out", "executable")); err != nil || string(got) != python {
		t.Fatalf("sys.executable = %q (%v), want %q", got, err, python)
	}
}
