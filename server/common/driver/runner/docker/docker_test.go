package docker

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/model"
)

const (
	probe = "kourou-probe"
	job   = "job"
)

var limits = model.Limits{CPUs: 1, Memory: 512 << 20, Pids: 32}

func dockerSocket(t *testing.T) string {
	t.Helper()
	socket := cmp.Or(os.Getenv("DOCKER_SOCKET"), "/var/run/docker.sock")
	if _, err := os.Stat(socket); err != nil {
		t.Skipf("no Docker socket at %s", socket)
	}
	if out, err := exec.Command("docker", "build", "-q", "-t", probe, "testdata/probe").CombinedOutput(); err != nil {
		t.Fatalf("build probe image: %v: %s", err, out)
	}
	return socket
}

func jobsVolume(t *testing.T, archive []byte) (string, string) {
	t.Helper()
	dir := t.TempDir()
	in, out := filepath.Join(dir, job, "in"), filepath.Join(dir, job, "out")
	for _, d := range []string{in, out} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(in, "archive"), archive, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(out, 0o777); err != nil {
		t.Fatal(err)
	}
	volume := "kourou-test-" + rand.Text()
	if out, err := exec.Command("docker", "volume", "create", "--driver", "local", "--opt", "type=none", "--opt", "o=bind", "--opt", "device="+dir, volume).CombinedOutput(); err != nil {
		t.Fatalf("create jobs volume: %v: %s", err, out)
	}
	t.Cleanup(func() {
		if out, err := exec.Command("docker", "volume", "rm", "-f", volume).CombinedOutput(); err != nil {
			t.Errorf("remove jobs volume: %v: %s", err, out)
		}
	})
	return volume, dir
}

func TestRunnerReadsItsArchiveAsNobodyWithNoNetworkNoSecretAndOnlyOutWritable(t *testing.T) {
	socket := dockerSocket(t)
	archive := []byte("archive bytes")
	volume, dir := jobsVolume(t, archive)

	err := New(socket, probe, volume).Run(context.Background(), job, limits)

	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	out, err := os.ReadFile(filepath.Join(dir, job, "out", "probe.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		User         string
		Network      bool
		RootWritable bool
		InWritable   bool
		Env          []string
		Archive      string
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("probe output %q: %v", out, err)
	}
	user := fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid())
	if os.Getuid() == 0 {
		user = "65534:65534"
	}
	sum := sha256.Sum256(archive)
	secrets := slices.ContainsFunc(got.Env, func(name string) bool { return strings.Contains(name, "DATABASE") || strings.HasPrefix(name, "S3_") })
	if got.User != user || got.Network || got.RootWritable || got.InWritable || secrets || got.Archive != hex.EncodeToString(sum[:]) {
		t.Fatalf("probe = %+v, want user %s, no network, read-only root and in, no secret and the archive in in", got, user)
	}
}

func TestStoppedRunnerIsARunnerFailure(t *testing.T) {
	socket := dockerSocket(t)
	tests := []struct {
		name    string
		archive string
		reason  string
	}{
		{"non-zero exit", "exit", "runner stopped with status 3"},
		{"over its memory limit", "memory", "runner stopped: over its memory limit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			volume, _ := jobsVolume(t, []byte(tt.archive))

			err := New(socket, probe, volume).Run(context.Background(), job, limits)

			if !errors.Is(err, model.ErrRunnerFailed) || err.Error() != tt.reason {
				t.Fatalf("Run = %v, want runner failure %q", err, tt.reason)
			}
		})
	}
}

func engineOn(image, archive string) func(t *testing.T) *Engine {
	return func(t *testing.T) *Engine {
		socket := dockerSocket(t)
		volume, _ := jobsVolume(t, []byte(archive))
		return New(socket, image, volume)
	}
}

func TestInfrastructureFailureIsNotARunnerFailure(t *testing.T) {
	tests := []struct {
		name   string
		engine func(t *testing.T) *Engine
	}{
		{"Docker unreachable", func(t *testing.T) *Engine { return New(t.TempDir()+"/docker.sock", probe, "kourou-missing-volume") }},
		{"missing image", engineOn("kourou-missing-image", "archive bytes")},
		{"command not found", engineOn(probe, "not found")},
		{"killed outside its memory limit", engineOn(probe, "killed")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.engine(t).Run(context.Background(), job, limits)

			if err == nil || errors.Is(err, model.ErrRunnerFailed) {
				t.Fatalf("Run = %v, want an error that is not a runner failure", err)
			}
		})
	}
}

func TestRunPastItsDeadlineStopsAndLeavesNoRunner(t *testing.T) {
	socket := dockerSocket(t)
	volume, _ := jobsVolume(t, []byte("sleep"))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	err := New(socket, probe, volume).Run(ctx, job, limits)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run = %v, want the deadline exceeded", err)
	}
	out, err := exec.Command("docker", "ps", "-aq", "--filter", "label=kourou.runner=true", "--filter", "ancestor="+probe).Output()
	if err != nil {
		t.Fatal(err)
	}
	if left := strings.TrimSpace(string(out)); left != "" {
		t.Fatalf("runners left = %s, want none", left)
	}
}
