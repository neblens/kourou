package api

import (
	"archive/tar"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/domain/job"
	"github.com/neblens/kourou/domain/model"
	"github.com/neblens/kourou/driver/runner/docker"
	"github.com/neblens/kourou/driver/runner/local"
)

type runFunc func(ctx context.Context, job string, limits model.Limits) error

type testRunner struct {
	jobs string
	runs map[string]runFunc
	ran  []string
}

func (r *testRunner) Run(ctx context.Context, job string, limits model.Limits) error {
	archive, err := os.ReadFile(filepath.Join(r.jobs, job, "in", "archive"))
	if err != nil {
		return err
	}
	sum := checksum(archive)
	r.ran = append(r.ran, sum)
	run, ok := r.runs[sum]
	if !ok {
		run = answer(r.jobs, `{"state":"accepted"}`, nil)
	}
	return run(ctx, job, limits)
}

func answer(jobs, verdict string, err error) runFunc {
	return func(_ context.Context, job string, _ model.Limits) error {
		if verdict == "" {
			return err
		}
		return os.WriteFile(filepath.Join(jobs, job, "out", "verdict.json"), []byte(verdict), 0o644)
	}
}

type recordedRetries struct {
	job.Queue
	reasons  []string
	released int
}

func (q *recordedRetries) Release(ctx context.Context, id string) error {
	q.released++
	return q.Queue.Release(ctx, id)
}

func (q *recordedRetries) Retry(ctx context.Context, id string, delay time.Duration, reason string) error {
	q.reasons = append(q.reasons, reason)
	return q.Queue.Retry(ctx, id, delay, reason)
}

func drainChecks(t *testing.T, queue job.Queue, jobs string, runner model.RunnerBackend) {
	t.Helper()
	handlers := map[string]job.Handler{model.KindCheckModel: model.CheckModel(testConfig.Models, testConfig.Storage, runner, jobs)}
	if err := job.Drain(context.Background(), queue, model.CheckLease, handlers); err != nil {
		t.Fatalf("drain checks = %v", err)
	}
}

func checkOf(t *testing.T, server *httptest.Server, key, modelID, versionID string) map[string]any {
	t.Helper()
	res := call(t, http.MethodGet, server.URL+"/models/"+modelID+"/versions", key, nil)
	wantStatus(t, res, http.StatusOK)
	for _, v := range decode[[]struct {
		ID    string         `json:"id"`
		Check map[string]any `json:"check"`
	}](t, res) {
		if v.ID == versionID {
			return v.Check
		}
	}
	t.Fatalf("version %s not listed", versionID)
	return nil
}

func TestRunnerVerdictIsRecordedOnTheVersion(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	jobs := t.TempDir()
	tests := []struct {
		name string
		run  runFunc
		want map[string]any
	}{
		{"accepted", answer(jobs, `{"state":"accepted"}`+"\n", nil), map[string]any{"state": "accepted"}},
		{"refused", answer(jobs, `{"state":"refused","reason":"model.safetensors: offsets overlap"}`, nil), map[string]any{"state": "refused", "reason": "model.safetensors: offsets overlap"}},
		{"refused with control characters", answer(jobs, `{"state":"refused","reason":"bad\u0000\nfile"}`, nil), map[string]any{"state": "refused", "reason": "badfile"}},
		{"refused over 512 characters", answer(jobs, `{"state":"refused","reason":"`+strings.Repeat("é", 513)+`"}`, nil), map[string]any{"state": "refused", "reason": strings.Repeat("é", 512)}},
		{"stopped by the runner backend", answer(jobs, "", fmt.Errorf("%w: over its memory limit", model.ErrRunnerFailed)), map[string]any{"state": "refused", "reason": "check stopped: over its memory limit"}},
		{"over the time limit", answer(jobs, "", context.DeadlineExceeded), map[string]any{"state": "refused", "reason": "check stopped: over the 10 minute time limit"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive := newArchive()
			stored := upload(t, server, org.key, modelID, tt.name, archive)

			drainChecks(t, testConfig.Jobs, jobs, &testRunner{jobs: jobs, runs: map[string]runFunc{checksum(archive): tt.run}})

			if got := checkOf(t, server, org.key, modelID, stored.ID); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("check = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestInvalidRunnerResultRefusesTheVersion(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	jobs := t.TempDir()
	tests := []struct {
		name string
		out  string
	}{
		{"no output", ""},
		{"not JSON", "accepted"},
		{"unknown field", `{"state":"accepted","score":1}`},
		{"unknown state", `{"state":"maybe"}`},
		{"refused without a reason", `{"state":"refused"}`},
		{"refused with only control characters", `{"state":"refused","reason":"\u0000"}`},
		{"accepted with a reason", `{"state":"accepted","reason":"looks fine"}`},
		{"data after the verdict", `{"state":"accepted"}{"state":"accepted"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			archive := newArchive()
			stored := upload(t, server, org.key, modelID, tt.name, archive)

			drainChecks(t, testConfig.Jobs, jobs, &testRunner{jobs: jobs, runs: map[string]runFunc{checksum(archive): answer(jobs, tt.out, nil)}})

			if got, want := checkOf(t, server, org.key, modelID, stored.ID), map[string]any{"state": "refused", "reason": "the check produced an invalid result"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("check = %v, want %v", got, want)
			}
		})
	}
}

func TestRunnerInfrastructureErrorRetriesTheCheckAndLeavesTheVersionPending(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	archive := newArchive()
	stored := upload(t, server, org.key, modelID, "v1", archive)
	jobs := t.TempDir()
	queue := &recordedRetries{Queue: testConfig.Jobs}
	unreachable := errors.New("docker unreachable")

	drainChecks(t, queue, jobs, &testRunner{jobs: jobs, runs: map[string]runFunc{checksum(archive): answer(jobs, "", unreachable)}})

	if !slices.Contains(queue.reasons, unreachable.Error()) {
		t.Fatalf("retry reasons = %v, want %q", queue.reasons, unreachable)
	}
	if got, want := checkOf(t, server, org.key, modelID, stored.ID), map[string]any{"state": "pending"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("check = %v, want %v", got, want)
	}
}

func TestCheckStoppedByAWorkerShutdownIsReleasedForRetry(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	archive := newArchive()
	upload(t, server, org.key, modelID, "v1", archive)
	jobs := t.TempDir()
	queue := &recordedRetries{Queue: testConfig.Jobs}
	ctx, shutdown := context.WithCancel(context.Background())
	runner := &testRunner{jobs: jobs, runs: map[string]runFunc{checksum(archive): func(ctx context.Context, _ string, _ model.Limits) error {
		shutdown()
		return ctx.Err()
	}}}

	err := job.Drain(ctx, queue, model.CheckLease, map[string]job.Handler{model.KindCheckModel: model.CheckModel(testConfig.Models, testConfig.Storage, runner, jobs)})

	if err != nil || queue.released != 1 || len(queue.reasons) != 0 {
		t.Fatalf("drain = %v with %d releases and retries %v, want one successful release and no retry", err, queue.released, queue.reasons)
	}
}

func TestDeletedVersionIsNotChecked(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	archive := newArchive()
	stored := upload(t, server, org.key, modelID, "v1", archive)
	wantStatus(t, call(t, http.MethodDelete, server.URL+"/models/"+modelID+"/versions/"+stored.ID, org.key, nil), http.StatusNoContent)
	jobs := t.TempDir()
	runner := &testRunner{jobs: jobs}

	drainChecks(t, testConfig.Jobs, jobs, runner)

	if slices.Contains(runner.ran, checksum(archive)) {
		t.Fatal("the deleted version's archive was handed to the runner")
	}
}

type member struct {
	header tar.Header
	body   []byte
}

func regular(name string, body []byte) member {
	return member{tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}, body}
}

func tarOf(t *testing.T, members ...member) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, m := range members {
		if err := w.WriteHeader(&m.header); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(m.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func safetensors(data []byte) []byte {
	header := []byte(`{"w":{"dtype":"F32","shape":[1],"data_offsets":[0,4]}}`)
	return append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(header))), header...), data...)
}

func localBackend(t *testing.T, jobs string) model.RunnerBackend {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed")
	}
	return local.New("../runners/check/check.py", jobs)
}

func dockerBackend(t *testing.T, jobs string) model.RunnerBackend {
	return dockerImage(t, cmp.Or(os.Getenv("CHECK_IMAGE"), "kourou-check"), jobs)
}

func dockerImage(t *testing.T, image, jobs string) model.RunnerBackend {
	t.Helper()
	socket := cmp.Or(os.Getenv("DOCKER_SOCKET"), "/var/run/docker.sock")
	if _, err := os.Stat(socket); err != nil {
		t.Skipf("no Docker socket at %s", socket)
	}
	if err := exec.Command("docker", "image", "inspect", image).Run(); err != nil {
		t.Skipf("no %s image: %v", image, err)
	}
	if err := os.Chmod(jobs, 0o755); err != nil {
		t.Fatal(err)
	}
	volume := "kourou-test-" + rand.Text()
	if out, err := exec.Command("docker", "volume", "create", "--driver", "local", "--opt", "type=none", "--opt", "o=bind", "--opt", "device="+jobs, volume).CombinedOutput(); err != nil {
		t.Fatalf("create jobs volume: %v: %s", err, out)
	}
	t.Cleanup(func() {
		if out, err := exec.Command("docker", "volume", "rm", "-f", volume).CombinedOutput(); err != nil {
			t.Errorf("remove jobs volume: %v: %s", err, out)
		}
	})
	return docker.New(socket, image, volume)
}

func TestStoredArchiveIsCheckedByEachRunnerBackend(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	config := regular("config.json", []byte(`{}`))
	backends := []struct {
		name    string
		backend func(t *testing.T, jobs string) model.RunnerBackend
	}{
		{"local", localBackend},
		{"docker", dockerBackend},
	}
	tests := []struct {
		name    string
		archive []byte
		state   string
		naming  string
	}{
		{"valid safetensors", tarOf(t, config, regular("model.safetensors", safetensors([]byte{0, 0, 128, 63}))), "accepted", ""},
		{"truncated safetensors", tarOf(t, config, regular("model.safetensors", safetensors([]byte{0, 0}))), "refused", "model.safetensors"},
	}
	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			jobs := t.TempDir()
			backend := b.backend(t, jobs)
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					stored := upload(t, server, org.key, modelID, b.name+" "+tt.name, tt.archive)

					drainChecks(t, testConfig.Jobs, jobs, &testRunner{jobs: jobs, runs: map[string]runFunc{checksum(tt.archive): backend.Run}})

					got := checkOf(t, server, org.key, modelID, stored.ID)
					if reason, _ := got["reason"].(string); got["state"] != tt.state || !strings.Contains(reason, tt.naming) {
						t.Fatalf("check = %v, want %s naming %q", got, tt.state, tt.naming)
					}
				})
			}
		})
	}
}
