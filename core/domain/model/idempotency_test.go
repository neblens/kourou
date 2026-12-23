package model

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"go.opentelemetry.io/otel/log/noop"

	"github.com/neblens/kourou/core/domain/organization"
)

type recordedCreations struct {
	Repository
	requests []string
}

func (r *recordedCreations) CreateModel(_ context.Context, _, name, _ string, builds []DeclaredBuild, tags map[string]string, key Idempotency) (Model, error) {
	r.requests = append(r.requests, key.Request)
	return Model{Name: name, Tags: tags, Builds: builds}, nil
}

func (r *recordedCreations) CreateVersion(_ context.Context, _, _ string, v Version, key Idempotency) (Version, error) {
	r.requests = append(r.requests, key.Request)
	return v, nil
}

func (r *recordedCreations) CreateBuild(_ context.Context, _ string, _ FileRef, _ Build, _ time.Time, _ Upload, _ int64, key Idempotency) error {
	r.requests = append(r.requests, key.Request)
	return nil
}

func (r *recordedCreations) IdempotentCreation(context.Context, string, string) (string, FileRef, error) {
	return "", FileRef{}, ErrNotFound
}

func (r *recordedCreations) DeclaredBuilds(context.Context, string, string) ([]DeclaredBuild, error) {
	return []DeclaredBuild{{Runtime: "onnxruntime", Quantizations: quantizations}}, nil
}

func (r *recordedCreations) StorageLocation(context.Context, string) (StorageLocation, error) {
	return StorageLocation{Name: DefaultLocation}, nil
}

func (r *recordedCreations) CheckTagLimits(context.Context, string, string, int64) error {
	return nil
}

type openStorage struct{ Storage }

func (openStorage) CreateUpload(context.Context, string) (string, error) { return "upload", nil }

func anywhere(context.Context, string) (Storage, error) { return openStorage{}, nil }

type openKeys struct{ Keys }

func (openKeys) NewDataKey(context.Context) (string, error) { return "wrapped", nil }

type creation func(repo Repository) error

const testKey = "retry-1"

var (
	testOrganization = uuid.NewV7().String()
	testModel        = uuid.NewV7().String()
	testVersion      = uuid.NewV7().String()
	testSHA256       = strings.Repeat("ab", 32)
)

func createModelAs(name string, builds []DeclaredBuild, tags []Tag) creation {
	return func(repo Repository) error {
		_, err := CreateModel(context.Background(), repo, testOrganization, name, builds, tags, testKey)
		return err
	}
}

func createVersionAs(modelID, name, key string) creation {
	return func(repo Repository) error {
		_, err := CreateVersion(context.Background(), repo, testOrganization, modelID, name, key)
		return err
	}
}

func startBuildAs(versionID string, b Build, lifetime int64) creation {
	return func(repo Repository) error {
		_, err := StartBuildUpload(context.Background(), noop.NewLoggerProvider(), repo, anywhere, openKeys{}, testOrganization, FileRef{ModelID: testModel, VersionID: versionID}, b, 1<<30, organization.Unlimited, lifetime, testKey)
		return err
	}
}

func declared(runtime string, quantizations ...string) DeclaredBuild {
	return DeclaredBuild{Runtime: runtime, Quantizations: quantizations}
}

func build(runtime, quantization, sha256 string, size int64) Build {
	return Build{Runtime: runtime, Quantization: quantization, SHA256: sha256, Size: size}
}

func TestAnIdempotencyKeyIsOneTo255PrintableASCIICharacters(t *testing.T) {
	accepted := []struct {
		name string
		key  string
	}{
		{"1 character", "a"},
		{"255 characters", strings.Repeat("~", 255)},
		{"inner space", "nightly build 42"},
	}
	for _, tt := range accepted {
		t.Run(tt.name, func(t *testing.T) {
			repo := &recordedCreations{}

			err := createVersionAs(testModel, "v1", tt.key)(repo)

			if err != nil || len(repo.requests) != 1 {
				t.Fatalf("error = %v with %d creations, want none and 1", err, len(repo.requests))
			}
		})
	}
	refused := []struct {
		name string
		key  string
	}{
		{"256 characters", strings.Repeat("a", 256)},
		{"non-ASCII", "clé"},
		{"control character", "retry\t1"},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			repo := &recordedCreations{}

			err := createVersionAs(testModel, "v1", tt.key)(repo)

			if !errors.Is(err, ErrInvalidIdempotencyKey) || len(repo.requests) != 0 {
				t.Fatalf("error = %v with %d creations, want %v and none", err, len(repo.requests), ErrInvalidIdempotencyKey)
			}
		})
	}
}

func requestsOf(t *testing.T, first, second creation) (string, string) {
	t.Helper()
	repo := &recordedCreations{}
	if err := first(repo); err != nil {
		t.Fatal(err)
	}
	if err := second(repo); err != nil {
		t.Fatal(err)
	}
	return repo.requests[0], repo.requests[1]
}

func TestTwoRequestsAreTheSameWhenTheirValidatedValuesMatch(t *testing.T) {
	both := []DeclaredBuild{declared("onnxruntime", "fp32", "int8"), declared("litert", "int8")}
	same := []struct {
		name          string
		first, second creation
	}{
		{"onnx and onnxruntime", createModelAs("detector", []DeclaredBuild{declared("onnx", "fp32")}, nil), createModelAs("detector", []DeclaredBuild{declared("onnxruntime", "fp32")}, nil)},
		{"a name and its trimmed form", createModelAs(" detector ", both, nil), createModelAs("detector", both, nil)},
		{"no tags and empty tags", createModelAs("detector", both, nil), createModelAs("detector", both, []Tag{})},
		{"builds in another order", createModelAs("detector", both, nil), createModelAs("detector", []DeclaredBuild{both[1], both[0]}, nil)},
		{"quantizations in another order", createModelAs("detector", both, nil), createModelAs("detector", []DeclaredBuild{declared("onnxruntime", "int8", "fp32"), both[1]}, nil)},
		{"tags in another order", createModelAs("detector", both, []Tag{{"project", "acme"}, {"site", "lyon"}}), createModelAs("detector", both, []Tag{{"site", "lyon"}, {"project", "acme"}})},
		{"a version name and its trimmed form", createVersionAs(testModel, " v1 ", testKey), createVersionAs(testModel, "v1", testKey)},
		{"a build of onnx and of onnxruntime", startBuildAs(testVersion, build("onnx", "fp32", testSHA256, 10), DefaultUploadLifetime), startBuildAs(testVersion, build("onnxruntime", "fp32", testSHA256, 10), DefaultUploadLifetime)},
		{"a checksum in either case", startBuildAs(testVersion, build("onnxruntime", "fp32", strings.ToUpper(testSHA256), 10), DefaultUploadLifetime), startBuildAs(testVersion, build("onnxruntime", "fp32", testSHA256, 10), DefaultUploadLifetime)},
	}
	for _, tt := range same {
		t.Run(tt.name, func(t *testing.T) {
			first, second := requestsOf(t, tt.first, tt.second)

			if first == "" || first != second {
				t.Fatalf("requests = %q and %q, want the same", first, second)
			}
		})
	}
	different := []struct {
		name          string
		first, second creation
	}{
		{"another model name", createModelAs("detector", both, nil), createModelAs("classifier", both, nil)},
		{"another declared build", createModelAs("detector", both, nil), createModelAs("detector", both[:1], nil)},
		{"another tag value", createModelAs("detector", both, []Tag{{"project", "acme"}}), createModelAs("detector", both, []Tag{{"project", "beta"}})},
		{"another version name", createVersionAs(testModel, "v1", testKey), createVersionAs(testModel, "v2", testKey)},
		{"another parent model", createVersionAs(testModel, "v1", testKey), createVersionAs(uuid.NewV7().String(), "v1", testKey)},
		{"another parent version", startBuildAs(testVersion, build("onnxruntime", "fp32", testSHA256, 10), DefaultUploadLifetime), startBuildAs(uuid.NewV7().String(), build("onnxruntime", "fp32", testSHA256, 10), DefaultUploadLifetime)},
		{"another quantization", startBuildAs(testVersion, build("onnxruntime", "fp32", testSHA256, 10), DefaultUploadLifetime), startBuildAs(testVersion, build("onnxruntime", "int8", testSHA256, 10), DefaultUploadLifetime)},
		{"another size", startBuildAs(testVersion, build("onnxruntime", "fp32", testSHA256, 10), DefaultUploadLifetime), startBuildAs(testVersion, build("onnxruntime", "fp32", testSHA256, 11), DefaultUploadLifetime)},
		{"another upload lifetime", startBuildAs(testVersion, build("onnxruntime", "fp32", testSHA256, 10), DefaultUploadLifetime), startBuildAs(testVersion, build("onnxruntime", "fp32", testSHA256, 10), DefaultUploadLifetime+1)},
	}
	for _, tt := range different {
		t.Run(tt.name, func(t *testing.T) {
			first, second := requestsOf(t, tt.first, tt.second)

			if first == "" || first == second {
				t.Fatalf("requests = %q and %q, want two different ones", first, second)
			}
		})
	}
}

type committedMeanwhile struct {
	recordedCreations
	started FileRef
	full    bool
}

func (r *committedMeanwhile) CreateBuild(ctx context.Context, organizationID string, f FileRef, b Build, expiresAt time.Time, u Upload, limit int64, key Idempotency) error {
	r.started = f
	return r.recordedCreations.CreateBuild(ctx, organizationID, f, b, expiresAt, u, limit, key)
}

func (r *committedMeanwhile) IdempotentCreation(context.Context, string, string) (string, FileRef, error) {
	if !r.full {
		return "", FileRef{}, ErrNotFound
	}
	return r.requests[0], r.started, nil
}

func (r *committedMeanwhile) CheckTagLimits(context.Context, string, string, int64) error {
	if r.started.BuildID == "" {
		return nil
	}
	r.full = true
	return ErrStorageLimit
}

func (r *committedMeanwhile) UploadStatus(_ context.Context, _ string, f FileRef) (UploadStatus, error) {
	return UploadStatus{ID: f.BuildID, State: StateUploading, Size: 10}, nil
}

func TestARetryFindingTheStorageTakenByItsFirstAttemptReturnsThatAttemptsBuild(t *testing.T) {
	repo := &committedMeanwhile{}
	start := func() (UploadStatus, error) {
		return StartBuildUpload(context.Background(), noop.NewLoggerProvider(), repo, anywhere, openKeys{}, testOrganization, FileRef{ModelID: testModel, VersionID: testVersion}, build("onnxruntime", "fp32", testSHA256, 10), 1<<30, organization.Unlimited, DefaultUploadLifetime, testKey)
	}
	first, err := start()
	if err != nil {
		t.Fatal(err)
	}

	retried, err := start()

	if err != nil || retried.ID != first.ID {
		t.Fatalf("retry = %q, %v, want build %q", retried.ID, err, first.ID)
	}
}
