package model_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
)

const (
	orgID         = "org"
	invalidExport = "the export produced an invalid result"
)

type buildRepo struct {
	model.Repository
	build     model.Build
	version   model.Version
	deleted   bool
	recordErr error
	recorded  []model.Build
}

func (r *buildRepo) BuildToExport(_ context.Context, organisationID, buildID string) (model.Build, model.Version, error) {
	if organisationID != orgID || buildID != r.build.ID {
		return model.Build{}, model.Version{}, model.ErrNotFound
	}
	return r.build, r.version, nil
}

func (r *buildRepo) RecordBuild(_ context.Context, organisationID, buildID string, b model.Build) error {
	if r.recordErr != nil {
		return r.recordErr
	}
	if r.deleted || organisationID != orgID || buildID != r.build.ID {
		return model.ErrNotFound
	}
	r.recorded = append(r.recorded, b)
	return nil
}

type memStorage struct {
	model.Storage
	objects map[string][]byte
}

func (s memStorage) Put(_ context.Context, key string, r io.Reader, size int64) error {
	b, err := io.ReadAll(io.LimitReader(r, size))
	if err == nil && int64(len(b)) < size {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		return err
	}
	s.objects[key] = b
	return nil
}

func (s memStorage) Get(_ context.Context, key string) (io.ReadCloser, error) {
	b, ok := s.objects[key]
	if !ok {
		return nil, model.ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (s memStorage) Delete(_ context.Context, keys ...string) error {
	for _, key := range keys {
		delete(s.objects, key)
	}
	return nil
}

type exportFixture struct {
	repo    *buildRepo
	storage memStorage
	jobs    string
	archive []byte
}

func newExport(t *testing.T, runtime, quantization string) exportFixture {
	t.Helper()
	storage := memStorage{objects: map[string][]byte{}}
	archive := []byte("archive bytes")
	v := model.Version{ID: uuid.NewV7().String(), SHA256: "version-sha256", Object: uuid.NewV7().String()}
	if err := storage.Put(context.Background(), archiveKey(v), bytes.NewReader(archive), int64(len(archive))); err != nil {
		t.Fatal(err)
	}
	b := model.Build{ID: uuid.NewV7().String(), VersionID: v.ID, Runtime: runtime, Quantization: quantization, State: model.BuildPending}
	return exportFixture{repo: &buildRepo{build: b, version: v}, storage: storage, jobs: t.TempDir(), archive: archive}
}

func archiveKey(v model.Version) string {
	return "orgs/" + orgID + "/versions/" + v.ID + "/archive/" + v.Object
}

func (f exportFixture) run(t *testing.T, runner runnerFunc) error {
	t.Helper()
	payload, err := json.Marshal(model.ExportRequest{BuildID: f.repo.build.ID})
	if err != nil {
		t.Fatal(err)
	}
	j := job.Job{ID: "job", OrganisationID: orgID, Kind: model.KindExportModel, Payload: payload}
	return model.ExportModel(f.repo, f.storage, runner, f.jobs)(context.Background(), j)
}

type runnerFunc func(job string) error

func (r runnerFunc) Run(_ context.Context, job string, _ model.Limits) error {
	return r(job)
}

func (f exportFixture) out(job, name string) string {
	return filepath.Join(f.jobs, job, "out", name)
}

func (f exportFixture) builds() []string {
	var stored []string
	for key := range f.storage.objects {
		if strings.HasPrefix(key, "orgs/"+orgID+"/versions/"+f.repo.version.ID+"/"+model.FileBuild+"/") {
			stored = append(stored, key)
		}
	}
	return stored
}

func answer(t *testing.T, f exportFixture, result string, onnx []byte) runnerFunc {
	return func(job string) error {
		if onnx != nil {
			if err := os.WriteFile(f.out(job, "model.onnx"), onnx, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return os.WriteFile(f.out(job, "result.json"), []byte(result), 0o644)
	}
}

func TestReadyExportIsStoredBesideItsVersionAndRecordedWithItsSizeAndChecksum(t *testing.T) {
	f := newExport(t, "onnxruntime", "fp32")
	onnx := []byte("onnx bytes")
	var input map[string]string
	ready := answer(t, f, `{"state":"ready"}`, onnx)
	runner := func(job string) error {
		if got, err := os.ReadFile(filepath.Join(f.jobs, job, "in", "archive")); err != nil || !bytes.Equal(got, f.archive) {
			t.Errorf("in/archive = %q (%v), want %q", got, err, f.archive)
		}
		data, err := os.ReadFile(filepath.Join(f.jobs, job, "in", "build.json"))
		if err == nil {
			err = json.Unmarshal(data, &input)
		}
		if err != nil {
			t.Errorf("in/build.json = %q: %v", data, err)
		}
		return ready(job)
	}

	err := f.run(t, runner)

	if err != nil || len(f.repo.recorded) != 1 {
		t.Fatalf("export = %v recording %+v, want one build recorded", err, f.repo.recorded)
	}
	got := f.repo.recorded[0]
	sum := sha256.Sum256(onnx)
	if want := (model.Build{State: model.BuildReady, Size: int64(len(onnx)), SHA256: hex.EncodeToString(sum[:]), Object: got.Object}); got != want || !validUUID(got.Object) {
		t.Fatalf("recorded = %+v, want %+v under a new object id", got, want)
	}
	if want := map[string]string{"build_id": f.repo.build.ID, "version_id": f.repo.version.ID, "version_sha256": f.repo.version.SHA256}; !reflect.DeepEqual(input, want) {
		t.Fatalf("build input = %v, want %v", input, want)
	}
	body, err := f.storage.Get(context.Background(), "orgs/"+orgID+"/versions/"+f.repo.version.ID+"/build/"+got.Object)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = body.Close() }()
	if stored, err := io.ReadAll(body); err != nil || !bytes.Equal(stored, onnx) {
		t.Fatalf("stored build = %q (%v), want %q", stored, err, onnx)
	}
}

func TestFailedExportIsRecordedWithItsReason(t *testing.T) {
	f := newExport(t, "onnxruntime", "fp32")

	err := f.run(t, answer(t, f, `{"state":"failed","reason":"operator Foo has no ONNX export"}`, nil))

	if want := []model.Build{{State: model.BuildFailed, FailureReason: "operator Foo has no ONNX export"}}; err != nil || !reflect.DeepEqual(f.repo.recorded, want) {
		t.Fatalf("export = %v recording %+v, want %+v", err, f.repo.recorded, want)
	}
}

func TestStoppedRunnerFailsTheBuildWithWhyItStopped(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		reason string
	}{
		{"stopped by the runner backend", fmt.Errorf("%w: over its memory limit", model.ErrRunnerFailed), "export stopped: over its memory limit"},
		{"over the time limit", context.DeadlineExceeded, "export stopped: over the 30 minute time limit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newExport(t, "onnxruntime", "fp32")

			err := f.run(t, func(string) error { return tt.err })

			if want := []model.Build{{State: model.BuildFailed, FailureReason: tt.reason}}; err != nil || !reflect.DeepEqual(f.repo.recorded, want) {
				t.Fatalf("export = %v recording %+v, want %+v", err, f.repo.recorded, want)
			}
		})
	}
}

func TestInvalidExportResultFailsTheBuildAndStoresNothing(t *testing.T) {
	tests := []struct {
		name     string
		onnxSize int64
	}{
		{"ready without model.onnx", 0},
		{"model.onnx over 2 GiB", 2<<30 + 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newExport(t, "onnxruntime", "fp32")

			err := f.run(t, func(job string) error {
				if tt.onnxSize > 0 {
					if err := os.WriteFile(f.out(job, "model.onnx"), nil, 0o644); err != nil {
						t.Fatal(err)
					}
					if err := os.Truncate(f.out(job, "model.onnx"), tt.onnxSize); err != nil {
						t.Fatal(err)
					}
				}
				return os.WriteFile(f.out(job, "result.json"), []byte(`{"state":"ready"}`), 0o644)
			})

			if want := []model.Build{{State: model.BuildFailed, FailureReason: invalidExport}}; err != nil || !reflect.DeepEqual(f.repo.recorded, want) {
				t.Fatalf("export = %v recording %+v, want %+v", err, f.repo.recorded, want)
			}
			if stored := f.builds(); len(stored) != 0 {
				t.Fatalf("stored builds = %v, want none", stored)
			}
		})
	}
}

func TestUnsupportedRuntimeOrQuantizationFailsTheBuildWithoutARunner(t *testing.T) {
	tests := []struct {
		name         string
		runtime      string
		quantization string
	}{
		{"runtime", "litert", "fp32"},
		{"quantization", "onnxruntime", "int8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newExport(t, tt.runtime, tt.quantization)
			ran := false

			err := f.run(t, func(string) error {
				ran = true
				return nil
			})

			want := []model.Build{{State: model.BuildFailed, FailureReason: "runtime " + tt.runtime + " in " + tt.quantization + " is not supported"}}
			if err != nil || ran || !reflect.DeepEqual(f.repo.recorded, want) {
				t.Fatalf("export = %v with the runner run %t recording %+v, want %+v and no run", err, ran, f.repo.recorded, want)
			}
		})
	}
}

func TestUnrecordedBuildLeavesNoFile(t *testing.T) {
	tests := []struct {
		name    string
		deleted bool
		err     error
	}{
		{"build deleted while exporting", true, nil},
		{"recording fails", false, errors.New("connection reset")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newExport(t, "onnxruntime", "fp32")
			f.repo.deleted, f.repo.recordErr = tt.deleted, tt.err

			err := f.run(t, answer(t, f, `{"state":"ready"}`, []byte("onnx bytes")))

			if !errors.Is(err, tt.err) {
				t.Fatalf("export = %v, want %v", err, tt.err)
			}
			if stored := f.builds(); len(stored) != 0 {
				t.Fatalf("stored builds = %v, want none", stored)
			}
		})
	}
}

func validUUID(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil
}
