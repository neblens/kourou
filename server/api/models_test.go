package api

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/server/common/web"
)

func TestCreatedModelIsReturnedWithItsBuilds(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	builds := []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32", "int8"}}}

	res := call(t, http.MethodPost, server.URL+"/v1/models", org.key, map[string]any{"name": "detector", "builds": builds})

	wantStatus(t, res, http.StatusCreated)
	created := decode[model.Model](t, res)
	want := model.Model{ID: created.ID, Name: "detector", CreatedAt: created.CreatedAt, Tags: map[string]string{}, Builds: builds}
	if created.ID == "" || created.CreatedAt.IsZero() || !reflect.DeepEqual(created, want) {
		t.Fatalf("created = %+v, want %+v with an ID and a creation time", created, want)
	}
}

func TestCreatingAModelWithTheOnnxShorthandDeclaresOnnxruntime(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)

	created := registerModelDeclaring(t, server, org.key, "detector", []model.DeclaredBuild{{Runtime: "onnx", Quantizations: []string{"int8"}}})

	if want := []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"int8"}}}; !reflect.DeepEqual(created.Builds, want) {
		t.Fatalf("builds = %+v, want %+v", created.Builds, want)
	}
}

func TestModelIsReadWithItsBuilds(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	created := registerModelDeclaring(t, server, org.key, "detector", []model.DeclaredBuild{{Runtime: "litert", Quantizations: []string{"int8"}}})

	res := call(t, http.MethodGet, server.URL+"/v1/models/"+created.ID, org.key, nil)

	wantStatus(t, res, http.StatusOK)
	if got := decode[model.Model](t, res); !reflect.DeepEqual(got, created) {
		t.Fatalf("read = %+v, want %+v", got, created)
	}
}

func modelBuildURL(server *httptest.Server, modelID, runtime, quantization string) string {
	return modelURL(server, modelID) + "/builds/" + runtime + "/" + quantization
}

func TestAddingABuildToAModelLetsItsUploadsIn(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	created := registerModelDeclaring(t, server, org.key, "detector", []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"int8"}}})
	tg := buildTarget(server, org, created.ID, createVersion(t, server, org.key, created.ID, "v1").ID)
	refused, _ := startPair(t, tg, org.key, "litert", "int8")

	res := call(t, http.MethodPut, modelBuildURL(server, created.ID, "litert", "int8"), org.key, nil)
	accepted, _ := startPair(t, tg, org.key, "litert", "int8")

	wantStatus(t, refused, http.StatusBadRequest)
	wantStatus(t, res, http.StatusOK)
	wantStatus(t, accepted, http.StatusCreated)
}

func TestDeletingABuildFromAModelRefusesItsNewUploadsButKeepsItsStoredOnes(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	created := registerModelDeclaring(t, server, org.key, "detector", []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32", "int8"}}})
	tg := buildTarget(server, org, created.ID, createVersion(t, server, org.key, created.ID, "v1").ID)
	content := newArchive()
	stored := decode[model.Build](t, tg.upload(t, server, org.key, content))

	res := call(t, http.MethodDelete, modelBuildURL(server, created.ID, stored.Runtime, stored.Quantization), org.key, nil)
	refused, _ := startPair(t, buildTarget(server, org, created.ID, createVersion(t, server, org.key, created.ID, "v2").ID), org.key, stored.Runtime, stored.Quantization)

	wantStatus(t, res, http.StatusOK)
	wantStatus(t, refused, http.StatusBadRequest)
	if got := storedFile(t, org, tg, stored.ID); !bytes.Equal(got, content) {
		t.Fatalf("stored build holds %d bytes, want the %d uploaded", len(got), len(content))
	}
}

func TestAddingABuildOnlyAddsToTheModelsBuilds(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	declared := []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32", "int8"}}}
	tests := []struct {
		name         string
		runtime      string
		quantization string
		want         []model.DeclaredBuild
	}{
		{"a new quantization joins a declared runtime after its own", "onnxruntime", "fp16", []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32", "int8", "fp16"}}}},
		{"a new runtime comes after the declared ones", "litert", "int8", []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32", "int8"}}, {Runtime: "litert", Quantizations: []string{"int8"}}}},
		{"an already declared build changes nothing so a retry is safe", "onnxruntime", "int8", declared},
		{"onnx stands for onnxruntime", "onnx", "fp16", []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32", "int8", "fp16"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			created := registerModelDeclaring(t, server, org.key, tt.name, declared)

			res := call(t, http.MethodPut, modelBuildURL(server, created.ID, tt.runtime, tt.quantization), org.key, nil)

			wantStatus(t, res, http.StatusOK)
			if got := decode[model.Model](t, res).Builds; !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("builds = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestDeletingABuildOnlyRemovesItFromTheModelsBuilds(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	declared := []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32", "int8"}}, {Runtime: "litert", Quantizations: []string{"int8"}}}
	tests := []struct {
		name         string
		runtime      string
		quantization string
		want         []model.DeclaredBuild
	}{
		{"a quantization leaves its runtime", "onnxruntime", "fp32", []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"int8"}}, {Runtime: "litert", Quantizations: []string{"int8"}}}},
		{"the last quantization of a runtime takes the runtime with it", "litert", "int8", []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32", "int8"}}}},
		{"a build never declared changes nothing so a retry is safe", "executorch", "int8", declared},
		{"onnx stands for onnxruntime", "onnx", "int8", []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32"}}, {Runtime: "litert", Quantizations: []string{"int8"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			created := registerModelDeclaring(t, server, org.key, tt.name, declared)

			res := call(t, http.MethodDelete, modelBuildURL(server, created.ID, tt.runtime, tt.quantization), org.key, nil)

			wantStatus(t, res, http.StatusOK)
			if got := decode[model.Model](t, res).Builds; !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("builds = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestAddingOrDeletingAnInvalidBuildIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := registerModelDeclaring(t, server, org.key, "detector", []model.DeclaredBuild{{Runtime: "litert", Quantizations: []string{"int8"}}}).ID
	tests := []struct {
		name         string
		method       string
		runtime      string
		quantization string
		reason       string
	}{
		{"adding an unknown runtime", http.MethodPut, "tflite", "int8", "runtime must be one of onnxruntime, litert, executorch"},
		{"adding an unknown quantization", http.MethodPut, "litert", "int2", "quantization must be one of fp32, fp16, int8, int4"},
		{"deleting an unknown runtime", http.MethodDelete, "tflite", "int8", "runtime must be one of onnxruntime, litert, executorch"},
		{"deleting an unknown quantization", http.MethodDelete, "litert", "int2", "quantization must be one of fp32, fp16, int8, int4"},
		{"deleting the model's last build", http.MethodDelete, "litert", "int8", "at least one build is required"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, tt.method, modelBuildURL(server, modelID, tt.runtime, tt.quantization), org.key, nil)

			wantRefusal(t, res, http.StatusBadRequest, "invalid builds: "+tt.reason)
		})
	}
}

func TestInvalidBuildsAreRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	build := func(runtime string, quantizations ...string) map[string]any {
		return map[string]any{"runtime": runtime, "quantizations": quantizations}
	}
	tests := []struct {
		name   string
		builds []any
		reason string
	}{
		{"no build", []any{}, "at least one build is required"},
		{"builds missing", nil, "at least one build is required"},
		{"unknown runtime", []any{build("tflite", "fp32")}, "runtime must be one of onnxruntime, litert, executorch"},
		{"build with no quantization", []any{build("onnxruntime")}, "each build needs at least one quantization"},
		{"unknown quantization", []any{build("onnxruntime", "int2")}, "quantization must be one of fp32, fp16, int8, int4"},
		{"runtime declared twice", []any{build("onnxruntime", "fp32"), build("onnxruntime", "int8")}, "runtime onnxruntime is declared twice"},
		{"quantization declared twice in one build", []any{build("onnxruntime", "int8", "int8")}, "quantization int8 is declared twice for onnxruntime"},
		{"runtime declared twice through its shorthand", []any{build("onnx", "fp32"), build("onnxruntime", "int8")}, "runtime onnxruntime is declared twice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := map[string]any{"name": "detector"}
			if tt.builds != nil {
				body["builds"] = tt.builds
			}
			res := call(t, http.MethodPost, server.URL+"/v1/models", org.key, body)

			if want := `{"error":"invalid builds: ` + tt.reason + `"}` + "\n"; res.status != http.StatusBadRequest || string(res.body) != want {
				t.Fatalf("answer = %d %s, want 400 %s", res.status, res.body, want)
			}
		})
	}
}

func TestVersionsAreListedNewestFirstWithoutTheirBuilds(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	first := createVersion(t, server, org.key, modelID, "v1")
	second := createVersion(t, server, org.key, modelID, "v2")
	first = protect(t, server, org.key, first, modelID, true)

	res := call(t, http.MethodGet, versionsURL(server, modelID), org.key, nil)

	wantStatus(t, res, http.StatusOK)
	listed := func(v model.Version) map[string]any {
		return map[string]any{"id": v.ID, "name": v.Name, "created_at": v.CreatedAt.Format(time.RFC3339Nano), "protected": v.Protected, "used_storage": float64(0)}
	}
	if got, want := decode[web.Page[map[string]any]](t, res).Items, []map[string]any{listed(second), listed(first)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("versions = %+v, want %+v", got, want)
	}
}

func TestVersionWithoutBuildsIsReadWithAnEmptyBuildList(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	created := createVersion(t, server, org.key, modelID, "v1")

	res := call(t, http.MethodGet, versionURL(server, modelID, created.ID), org.key, nil)

	wantStatus(t, res, http.StatusOK)
	want := map[string]any{"id": created.ID, "name": "v1", "created_at": created.CreatedAt.Format(time.RFC3339Nano), "protected": false, "used_storage": float64(0), "builds": []any{}}
	if got := decode[map[string]any](t, res); !reflect.DeepEqual(got, want) {
		t.Fatalf("version = %+v, want %+v", got, want)
	}
}

func TestUploadedFileIsFetchedByteIdenticalWithItsSizeAndChecksum(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	archive := newArchive()

	stored := decode[model.Build](t, tg.upload(t, server, org.key, archive))

	got := storedFile(t, org, tg, stored.ID)

	if !bytes.Equal(got, archive) || stored.SHA256 != checksum(archive) || stored.Size != sizeOf(archive) {
		t.Fatalf("file = %q (sha %s, size %d), want %q (sha %s, size %d)", got, stored.SHA256, stored.Size, archive, checksum(archive), len(archive))
	}
}

func TestDeletedVersionLeavesTheListAndItsModelStays(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	created := registerModel(t, server, org.key, "detector")
	kept := createVersion(t, server, org.key, created.ID, "kept")
	deleted := createVersion(t, server, org.key, created.ID, "deleted")

	first := call(t, http.MethodDelete, versionURL(server, created.ID, deleted.ID), org.key, nil)
	again := call(t, http.MethodDelete, versionURL(server, created.ID, deleted.ID), org.key, nil)
	afterOne := listVersions(t, server, org.key, created.ID)
	wantStatus(t, call(t, http.MethodDelete, versionURL(server, created.ID, kept.ID), org.key, nil), http.StatusNoContent)

	wantStatus(t, first, http.StatusNoContent)
	wantStatus(t, again, http.StatusNotFound)
	if !reflect.DeepEqual(afterOne, []model.Version{kept}) {
		t.Fatalf("versions = %+v, want only [%+v]", afterOne, kept)
	}
	if versions := listVersions(t, server, org.key, created.ID); len(versions) != 0 || versions == nil {
		t.Fatalf("versions after deleting the last = %+v, want []", versions)
	}
	if found := decode[model.Model](t, call(t, http.MethodGet, modelURL(server, created.ID), org.key, nil)); !reflect.DeepEqual(found, created) {
		t.Fatalf("model = %+v, want %+v kept", found, created)
	}
}

func TestPutOfAStoredFileIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	archive := newArchive()
	links := tg.start(t, org.key, archive)
	wantStatus(t, put(t, server, links.URL, archive), http.StatusCreated)

	res := put(t, server, links.URL, newArchive())

	wantStatus(t, res, http.StatusConflict)
	if got := storedFile(t, org, tg, links.ID); !bytes.Equal(got, archive) {
		t.Fatalf("archive = %q, want %q", got, archive)
	}
}

func TestConcurrentPutsOfOneFileStoreOne(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	archive := newArchive()
	links := newTarget(t, server, org).start(t, org.key, archive)
	requests := []*http.Request{chunkRequest(t, server, links.URL, 0, len(archive), archive), chunkRequest(t, server, links.URL, 0, len(archive), archive)}
	statuses := make([]int, len(requests))
	errs := make([]error, len(requests))

	var wg sync.WaitGroup
	for i, req := range requests {
		wg.Go(func() {
			res, err := http.DefaultClient.Do(req)
			if err == nil {
				statuses[i] = res.StatusCode
				err = res.Body.Close()
			}
			errs[i] = err
		})
	}
	wg.Wait()

	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	slices.Sort(statuses)
	if want := []int{http.StatusCreated, http.StatusConflict}; !slices.Equal(statuses, want) {
		t.Fatalf("statuses = %v, want %v", statuses, want)
	}
	if objects := objectsUnder(t, "orgs/"+org.id+"/"); len(objects) != 1 {
		t.Fatalf("objects = %v, want exactly one", objects)
	}
}

func TestInvalidUploadRequestsAreRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	versions := "/v1/models/" + modelID + "/versions"
	builds := versions + "/" + createVersion(t, server, org.key, modelID, "v1").ID + "/builds"
	with := func(body map[string]any, field string, value any) map[string]any {
		body[field] = value
		if value == nil {
			delete(body, field)
		}
		return body
	}
	tests := []struct {
		name   string
		path   string
		body   map[string]any
		reason string
	}{
		{"version file field", versions, map[string]any{"name": "v1", "sha256": checksum(newArchive())}, "invalid request: expected a JSON object with only the documented fields"},
		{"checksum", builds, with(buildRequest(newArchive()), "sha256", "abc"), "invalid upload: checksum must be 64 hex characters of SHA-256"},
		{"size under 1 byte", builds, with(buildRequest(newArchive()), "size", 0), "invalid upload: size must be at least 1 byte"},
		{"upload lifetime under 1 hour", builds, with(buildRequest(newArchive()), "upload_lifetime", 3599), "invalid upload: upload lifetime must be 3600 to 2592000 seconds"},
		{"upload lifetime over 30 days", builds, with(buildRequest(newArchive()), "upload_lifetime", 2592001), "invalid upload: upload lifetime must be 3600 to 2592000 seconds"},
		{"missing runtime", builds, with(buildRequest(newArchive()), "runtime", nil), "invalid upload: runtime must be one of onnxruntime, litert, executorch"},
		{"unsupported runtime", builds, with(buildRequest(newArchive()), "runtime", "tflite"), "invalid upload: runtime must be one of onnxruntime, litert, executorch"},
		{"unsupported quantization", builds, with(buildRequest(newArchive()), "quantization", "int2"), "invalid upload: quantization must be one of fp32, fp16, int8, int4"},
		{"unknown build field", builds, with(buildRequest(newArchive()), "name", "v1"), "invalid request: expected a JSON object with only the documented fields"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPost, server.URL+tt.path, org.key, tt.body)

			wantStatus(t, res, http.StatusBadRequest)
			if reason := decode[struct{ Error string }](t, res).Error; reason != tt.reason {
				t.Fatalf("reason = %q, want %q", reason, tt.reason)
			}
		})
	}
}

func TestCreatingAVersionOrBuildUnderAMissingParentIsNotFound(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t), newTenant(t)
	foreignModel := newModel(t, server, owner.key, "detector")
	foreignVersion := createVersion(t, server, owner.key, foreignModel, "v1")
	modelID, otherModelID := newModel(t, server, other.key, "detector"), newModel(t, server, other.key, "classifier")
	otherModelsVersion := createVersion(t, server, other.key, otherModelID, "v1")
	deletedModel := newModel(t, server, other.key, "deleted")
	wantStatus(t, call(t, http.MethodDelete, modelURL(server, deletedModel), other.key, nil), http.StatusNoContent)
	version := map[string]any{"name": "v1"}
	tests := []struct {
		name string
		path string
		body map[string]any
	}{
		{"version on another organization's model", "/v1/models/" + foreignModel + "/versions", version},
		{"version on an unknown model", "/v1/models/" + uuid.NewV7().String() + "/versions", version},
		{"version on a deleted model", "/v1/models/" + deletedModel + "/versions", version},
		{"version on a malformed model", "/v1/models/not-a-uuid/versions", version},
		{"build on another model's version", "/v1/models/" + modelID + "/versions/" + otherModelsVersion.ID + "/builds", buildRequest(newArchive())},
		{"build on another organization's version", "/v1/models/" + foreignModel + "/versions/" + foreignVersion.ID + "/builds", buildRequest(newArchive())},
		{"build on a malformed version", "/v1/models/" + modelID + "/versions/not-a-uuid/builds", buildRequest(newArchive())},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPost, server.URL+tt.path, other.key, tt.body)

			wantStatus(t, res, http.StatusNotFound)
		})
	}
	for _, method := range []string{http.MethodPut, http.MethodDelete} {
		for _, owner := range []struct{ name, modelID string }{
			{"another organization's", foreignModel},
			{"an unknown", uuid.NewV7().String()},
			{"a deleted", deletedModel},
			{"a malformed", "not-a-uuid"},
		} {
			t.Run(method+" a build on "+owner.name+" model", func(t *testing.T) {
				res := call(t, method, modelBuildURL(server, owner.modelID, "litert", "int8"), other.key, nil)

				wantStatus(t, res, http.StatusNotFound)
			})
		}
	}
}

func TestOtherOrganizationsDeletedMisplacedOrMalformedIDsAnswerLikeMissingOnes(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t), newTenant(t)
	modelID := newModel(t, server, owner.key, "detector")
	stored := createVersion(t, server, owner.key, modelID, "v1")
	sibling := createVersion(t, server, owner.key, modelID, "v2")
	otherModelID := newModel(t, server, owner.key, "classifier")
	deletedVersion := createVersion(t, server, owner.key, modelID, "v3")
	wantStatus(t, call(t, http.MethodDelete, versionURL(server, modelID, deletedVersion.ID), owner.key, nil), http.StatusNoContent)
	deletedModel := newModel(t, server, owner.key, "deleted")
	orphan := createVersion(t, server, owner.key, deletedModel, "v1")
	wantStatus(t, call(t, http.MethodDelete, modelURL(server, deletedModel), owner.key, nil), http.StatusNoContent)
	tg := buildTarget(server, owner, modelID, stored.ID)
	storedBuild := decode[model.Build](t, tg.upload(t, server, owner.key, newArchive()))
	pendingBuild := tg.start(t, owner.key, newArchive())
	missing := uuid.NewV7().String()
	type answer struct {
		name    string
		key     string
		method  string
		path    string
		missing string
	}
	builds, missingBuilds := "/v1/models/"+modelID+"/versions/"+stored.ID+"/builds/", "/v1/models/"+modelID+"/versions/"+stored.ID+"/builds/"+missing
	var buildAnswers []answer
	for _, route := range []struct{ name, method, id, suffix string }{
		{"mint a link to", http.MethodPost, storedBuild.ID, "/links"},
		{"delete", http.MethodDelete, storedBuild.ID, ""},
		{"read the upload of", http.MethodGet, pendingBuild.ID, "/upload"},
		{"cancel the upload of", http.MethodDelete, pendingBuild.ID, "/upload"},
	} {
		buildAnswers = append(buildAnswers,
			answer{route.name + " another organization's build", other.key, route.method, builds + route.id + route.suffix, "/v1/models/" + missing + "/versions/" + missing + "/builds/" + missing + route.suffix},
			answer{route.name + " a build under another version", owner.key, route.method, "/v1/models/" + modelID + "/versions/" + sibling.ID + "/builds/" + route.id + route.suffix, missingBuilds + route.suffix},
			answer{route.name + " a build under another model", owner.key, route.method, "/v1/models/" + otherModelID + "/versions/" + stored.ID + "/builds/" + route.id + route.suffix, missingBuilds + route.suffix},
			answer{route.name + " a malformed build", owner.key, route.method, builds + "not-a-uuid" + route.suffix, missingBuilds + route.suffix},
		)
	}
	tests := append([]answer{
		{"read another organization's model", other.key, http.MethodGet, "/v1/models/" + modelID, "/v1/models/" + missing},
		{"read a malformed model", owner.key, http.MethodGet, "/v1/models/not-a-uuid", "/v1/models/" + missing},
		{"list another organization's versions", other.key, http.MethodGet, "/v1/models/" + modelID + "/versions", "/v1/models/" + missing + "/versions"},
		{"read another organization's version", other.key, http.MethodGet, "/v1/models/" + modelID + "/versions/" + stored.ID, "/v1/models/" + missing + "/versions/" + missing},
		{"delete another organization's version", other.key, http.MethodDelete, "/v1/models/" + modelID + "/versions/" + stored.ID, "/v1/models/" + missing + "/versions/" + missing},
		{"protect another organization's version", other.key, http.MethodPatch, "/v1/models/" + modelID + "/versions/" + stored.ID, "/v1/models/" + missing + "/versions/" + missing},
		{"protect a malformed version", owner.key, http.MethodPatch, "/v1/models/" + modelID + "/versions/not-a-uuid", "/v1/models/" + modelID + "/versions/" + missing},
		{"protect a version under another model", owner.key, http.MethodPatch, "/v1/models/" + otherModelID + "/versions/" + stored.ID, "/v1/models/" + modelID + "/versions/" + missing},
		{"protect a deleted version", owner.key, http.MethodPatch, "/v1/models/" + modelID + "/versions/" + deletedVersion.ID, "/v1/models/" + modelID + "/versions/" + missing},
		{"list the versions of a malformed model", owner.key, http.MethodGet, "/v1/models/not-a-uuid/versions", "/v1/models/" + missing + "/versions"},
		{"read a malformed version", owner.key, http.MethodGet, "/v1/models/" + modelID + "/versions/not-a-uuid", "/v1/models/" + modelID + "/versions/" + missing},
		{"delete a malformed version", owner.key, http.MethodDelete, "/v1/models/" + modelID + "/versions/not-a-uuid", "/v1/models/" + modelID + "/versions/" + missing},
		{"read a version under another model", owner.key, http.MethodGet, "/v1/models/" + otherModelID + "/versions/" + stored.ID, "/v1/models/" + modelID + "/versions/" + missing},
		{"delete a version under another model", owner.key, http.MethodDelete, "/v1/models/" + otherModelID + "/versions/" + stored.ID, "/v1/models/" + modelID + "/versions/" + missing},
		{"read a deleted version", owner.key, http.MethodGet, "/v1/models/" + modelID + "/versions/" + deletedVersion.ID, "/v1/models/" + modelID + "/versions/" + missing},
		{"read a version of a deleted model", owner.key, http.MethodGet, "/v1/models/" + deletedModel + "/versions/" + orphan.ID, "/v1/models/" + missing + "/versions/" + missing},
		{"delete a version of a deleted model", owner.key, http.MethodDelete, "/v1/models/" + deletedModel + "/versions/" + orphan.ID, "/v1/models/" + missing + "/versions/" + missing},
	}, buildAnswers...)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body any
			if tt.method == http.MethodPatch {
				body = map[string]bool{"protected": true}
			}
			got := call(t, tt.method, server.URL+tt.path, tt.key, body)
			want := call(t, tt.method, server.URL+tt.missing, tt.key, body)

			if got.status != http.StatusNotFound || got.status != want.status || !bytes.Equal(got.body, want.body) {
				t.Fatalf("answer = %d %s, want 404 like the missing one's %d %s", got.status, got.body, want.status, want.body)
			}
		})
	}
	wantStatus(t, call(t, http.MethodGet, versionURL(server, modelID, stored.ID), owner.key, nil), http.StatusOK)
	wantStatus(t, call(t, http.MethodPost, server.URL+builds+storedBuild.ID+"/links", owner.key, nil), http.StatusCreated)
	wantStatus(t, call(t, http.MethodGet, server.URL+builds+pendingBuild.ID+"/upload", owner.key, nil), http.StatusOK)
}
