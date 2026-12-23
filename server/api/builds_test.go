package api

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/neblens/kourou/core/domain/model"
)

func buildPair(runtime, quantization string, content []byte) map[string]any {
	body := map[string]any{"runtime": runtime, "sha256": checksum(content), "size": len(content)}
	if quantization != "" {
		body["quantization"] = quantization
	}
	return body
}

func startPair(t *testing.T, tg target, key, runtime, quantization string) (response, []byte) {
	t.Helper()
	content := newArchive()
	return call(t, http.MethodPost, tg.collection, key, buildPair(runtime, quantization, content)), content
}

func TestVersionIsReadWithItsStoredBuilds(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	version := createVersion(t, server, org.key, modelID, "v1")
	tg := buildTarget(server, org, modelID, version.ID)
	tests := []struct {
		runtime          string
		quantization     string
		wantRuntime      string
		wantQuantization string
	}{
		{"onnxruntime", "", "onnxruntime", "fp32"},
		{"litert", "int8", "litert", "int8"},
		{"onnx", "int8", "onnxruntime", "int8"},
	}
	var want []model.Build
	for _, tt := range tests {
		res, content := startPair(t, tg, org.key, tt.runtime, tt.quantization)
		wantStatus(t, res, http.StatusCreated)
		links := decode[pendingUpload](t, res)
		stored := put(t, server, links.URL, content)
		wantStatus(t, stored, http.StatusCreated)
		got := decode[model.Build](t, stored)
		build := model.Build{ID: links.ID, Runtime: tt.wantRuntime, Quantization: tt.wantQuantization, Size: int64(len(content)), SHA256: checksum(content), CreatedAt: got.CreatedAt, Location: "default", Encrypted: true}
		if got != build || got.CreatedAt.IsZero() {
			t.Fatalf("stored build = %+v, want %+v", got, build)
		}
		want = append(want, build)
		version.UsedStorage += build.Size
	}
	res, reserved := startPair(t, tg, org.key, "executorch", "int4")
	wantStatus(t, res, http.StatusCreated)
	unfinished := decode[pendingUpload](t, res)
	version.UsedStorage += sizeOf(reserved)

	res = call(t, http.MethodGet, versionURL(server, modelID, version.ID), org.key, nil)

	wantStatus(t, res, http.StatusOK)
	if got, want := decode[model.VersionDetail](t, res), (model.VersionDetail{Version: version, Builds: want}); !reflect.DeepEqual(got, want) {
		t.Fatalf("version = %+v, want %+v", got, want)
	}
	wantStatus(t, mintLink(t, tg, org.key, unfinished.ID, nil), http.StatusNotFound)
}

func TestASecondBuildWithTheSameRuntimeAndQuantizationIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	version := func(t *testing.T) target {
		return buildTarget(server, org, modelID, createVersion(t, server, org.key, modelID, uniqueName()).ID)
	}
	startFirst := func(t *testing.T, tg target) pendingUpload {
		res, _ := startPair(t, tg, org.key, "onnxruntime", "fp32")
		wantStatus(t, res, http.StatusCreated)
		return decode[pendingUpload](t, res)
	}
	storeFirst := func(t *testing.T, tg target) pendingUpload {
		res, content := startPair(t, tg, org.key, "onnxruntime", "fp32")
		wantStatus(t, res, http.StatusCreated)
		links := decode[pendingUpload](t, res)
		wantStatus(t, put(t, server, links.URL, content), http.StatusCreated)
		return links
	}
	stored := func(t *testing.T, tg target) target { storeFirst(t, tg); return tg }

	accepted := []struct {
		name         string
		first        func(t *testing.T, tg target) target
		runtime      string
		quantization string
	}{
		{"another quantization", stored, "onnxruntime", "int8"},
		{"another runtime", stored, "litert", "fp32"},
		{"the same pair on another version", func(t *testing.T, tg target) target { storeFirst(t, tg); return version(t) }, "onnxruntime", "fp32"},
		{"the same pair after canceling the first upload", func(t *testing.T, tg target) target {
			wantStatus(t, call(t, http.MethodDelete, tg.uploadURL(startFirst(t, tg).ID), org.key, nil), http.StatusNoContent)
			return tg
		}, "onnxruntime", "fp32"},
		{"the same pair after deleting the first stored build", func(t *testing.T, tg target) target {
			wantStatus(t, call(t, http.MethodDelete, tg.resource(storeFirst(t, tg).ID), org.key, nil), http.StatusNoContent)
			return tg
		}, "onnxruntime", "fp32"},
	}
	for _, tt := range accepted {
		t.Run(tt.name, func(t *testing.T) {
			tg := tt.first(t, version(t))

			res, _ := startPair(t, tg, org.key, tt.runtime, tt.quantization)

			wantStatus(t, res, http.StatusCreated)
		})
	}

	exists := func(t *testing.T, tg target) string {
		storeFirst(t, tg)
		return `{"error":"a build with this runtime and quantization already exists"}` + "\n"
	}
	refused := []struct {
		name         string
		first        func(t *testing.T, tg target) string
		quantization string
	}{
		{"the same pair stored", exists, "fp32"},
		{"the same pair still uploading, naming it to resume or cancel", func(t *testing.T, tg target) string {
			return `{"build_id":"` + startFirst(t, tg).ID + `","error":"a build with this runtime and quantization already exists"}` + "\n"
		}, "fp32"},
		{"quantization left out against an explicit fp32 stored", exists, ""},
	}
	for _, tt := range refused {
		t.Run(tt.name, func(t *testing.T) {
			tg := version(t)
			want := tt.first(t, tg)
			before := unfinishedUploadsUnder(t, tg.prefix)

			res, _ := startPair(t, tg, org.key, "onnxruntime", tt.quantization)

			if res.status != http.StatusConflict || string(res.body) != want {
				t.Fatalf("answer = %d %s, want 409 %s", res.status, res.body, want)
			}
			if after := unfinishedUploadsUnder(t, tg.prefix); !reflect.DeepEqual(after, before) {
				t.Fatalf("unfinished build uploads = %v, want %v left as they were", after, before)
			}
		})
	}
}

func TestABuildTheModelDoesNotDeclareIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := registerModelDeclaring(t, server, org.key, "detector", []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"int8"}}}).ID
	tg := buildTarget(server, org, modelID, createVersion(t, server, org.key, modelID, "v1").ID)

	res, _ := startPair(t, tg, org.key, "onnxruntime", "fp16")

	if want := `{"error":"invalid upload: model does not declare onnxruntime with fp16"}` + "\n"; res.status != http.StatusBadRequest || string(res.body) != want {
		t.Fatalf("answer = %d %s, want 400 %s", res.status, res.body, want)
	}
}
