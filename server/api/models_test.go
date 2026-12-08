package api

import (
	"bytes"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/model"
)

func TestCreatedModelIsReturnedWithItsBuilds(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	builds := []model.DeclaredBuild{{Runtime: "onnxruntime", Quantizations: []string{"fp32", "int8"}}}

	res := call(t, http.MethodPost, server.URL+"/models", org.key, map[string]any{"name": "detector", "builds": builds})

	wantStatus(t, res, http.StatusCreated)
	created := decode[model.Model](t, res)
	want := model.Model{ID: created.ID, Name: "detector", CreatedAt: created.CreatedAt, Tags: map[string]string{}, Builds: builds}
	if created.ID == "" || created.CreatedAt.IsZero() || !reflect.DeepEqual(created, want) {
		t.Fatalf("created = %+v, want %+v with an ID and a creation time", created, want)
	}
}

func TestModelIsReadWithItsBuilds(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	created := registerModelDeclaring(t, server, org.key, "detector", []model.DeclaredBuild{{Runtime: "litert", Quantizations: []string{"int8"}}})

	res := call(t, http.MethodGet, server.URL+"/models/"+created.ID, org.key, nil)

	wantStatus(t, res, http.StatusOK)
	if got := decode[model.Model](t, res); !reflect.DeepEqual(got, created) {
		t.Fatalf("read = %+v, want %+v", got, created)
	}
}

func TestModelsAreListedWithTheirBuilds(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	created := registerModelDeclaring(t, server, org.key, "detector", []model.DeclaredBuild{{Runtime: "litert", Quantizations: []string{"int8"}}})

	models := decode[[]model.Model](t, call(t, http.MethodGet, server.URL+"/models", org.key, nil))

	if !reflect.DeepEqual(models, []model.Model{created}) {
		t.Fatalf("models = %+v, want [%+v]", models, created)
	}
}

func TestNewModelHasNoVersions(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")

	res := call(t, http.MethodGet, server.URL+"/models/"+modelID+"/versions", org.key, nil)

	wantStatus(t, res, http.StatusOK)
	if got := strings.TrimSpace(string(res.body)); got != "[]" {
		t.Fatalf("versions = %s, want []", got)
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
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := map[string]any{"name": "detector"}
			if tt.builds != nil {
				body["builds"] = tt.builds
			}
			res := call(t, http.MethodPost, server.URL+"/models", org.key, body)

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

	res := call(t, http.MethodGet, versionsURL(server, modelID), org.key, nil)

	wantStatus(t, res, http.StatusOK)
	listed := func(v model.Version) map[string]any {
		return map[string]any{"id": v.ID, "name": v.Name, "created_at": v.CreatedAt.Format(time.RFC3339Nano)}
	}
	if got, want := decode[[]map[string]any](t, res), []map[string]any{listed(second), listed(first)}; !reflect.DeepEqual(got, want) {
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
	want := map[string]any{"id": created.ID, "name": "v1", "created_at": created.CreatedAt.Format(time.RFC3339Nano), "builds": []any{}}
	if got := decode[map[string]any](t, res); !reflect.DeepEqual(got, want) {
		t.Fatalf("version = %+v, want %+v", got, want)
	}
}

func TestReadingOrDeletingADeletedOrForeignVersionIsNotFound(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t), newTenant(t)
	modelID := newModel(t, server, other.key, "detector")
	deletedVersion := createVersion(t, server, other.key, modelID, "v1")
	wantStatus(t, call(t, http.MethodDelete, versionURL(server, modelID, deletedVersion.ID), other.key, nil), http.StatusNoContent)
	deletedModel := newModel(t, server, other.key, "deleted")
	orphan := createVersion(t, server, other.key, deletedModel, "v1")
	wantStatus(t, call(t, http.MethodDelete, modelURL(server, deletedModel), other.key, nil), http.StatusNoContent)
	foreignModel := newModel(t, server, owner.key, "detector")
	foreign := createVersion(t, server, owner.key, foreignModel, "v1")
	tests := []struct {
		name string
		url  string
	}{
		{"deleted version", versionURL(server, modelID, deletedVersion.ID)},
		{"version of a deleted model", versionURL(server, deletedModel, orphan.ID)},
		{"version of another organisation's model", versionURL(server, foreignModel, foreign.ID)},
	}
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		for _, tt := range tests {
			t.Run(method+" "+tt.name, func(t *testing.T) {
				res := call(t, method, tt.url, other.key, nil)

				wantStatus(t, res, http.StatusNotFound)
			})
		}
	}
	wantStatus(t, call(t, http.MethodGet, versionURL(server, foreignModel, foreign.ID), owner.key, nil), http.StatusOK)
}

func TestNamesAreNotUnique(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	firstModel := registerModel(t, server, org.key, "detector")
	secondModel := registerModel(t, server, org.key, "detector")

	first := createVersion(t, server, org.key, firstModel.ID, "v1")
	second := createVersion(t, server, org.key, firstModel.ID, "v1")

	if models := decode[[]model.Model](t, call(t, http.MethodGet, server.URL+"/models", org.key, nil)); !reflect.DeepEqual(models, []model.Model{firstModel, secondModel}) {
		t.Fatalf("models = %+v, want [%+v %+v]", models, firstModel, secondModel)
	}
	if versions := listVersions(t, server, org.key, firstModel.ID); !reflect.DeepEqual(versions, []model.Version{second, first}) {
		t.Fatalf("versions = %+v, want [%+v %+v]", versions, second, first)
	}
}

func TestModelsAreListedByName(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	zebra := registerModel(t, server, org.key, "zebra")
	antelope := registerModel(t, server, org.key, "antelope")

	models := decode[[]model.Model](t, call(t, http.MethodGet, server.URL+"/models", org.key, nil))

	if want := []model.Model{antelope, zebra}; !reflect.DeepEqual(models, want) {
		t.Fatalf("models = %+v, want %+v", models, want)
	}
}

func TestUploadedFileIsFetchedByteIdenticalWithItsSizeAndChecksum(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	archive := newArchive()
	stored := decode[struct{ ID string }](t, tg.upload(t, server, org.key, archive))

	got := call(t, http.MethodGet, tg.fileURL(stored.ID), org.key, nil)

	wantStatus(t, got, http.StatusOK)
	if !bytes.Equal(got.body, archive) || got.header.Get("Kourou-Sha256") != checksum(archive) || got.header.Get("Content-Length") != strconv.Itoa(len(archive)) {
		t.Fatalf("file = %q (sha %s, length %s), want %q (sha %s, length %d)", got.body, got.header.Get("Kourou-Sha256"), got.header.Get("Content-Length"), archive, checksum(archive), len(archive))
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
	if got := call(t, http.MethodGet, tg.fileURL(links.ID), org.key, nil); !bytes.Equal(got.body, archive) {
		t.Fatalf("archive = %q, want %q", got.body, archive)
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
	versions := "/models/" + modelID + "/versions"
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
		{"model name", "/models", map[string]any{"name": " detector"}, "invalid request: name must be 1 to 64 characters, with no control character or surrounding space"},
		{"version name missing", versions, map[string]any{}, "invalid request: name must be 1 to 64 characters, with no control character or surrounding space"},
		{"version name", versions, map[string]any{"name": "v1 "}, "invalid request: name must be 1 to 64 characters, with no control character or surrounding space"},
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
		{"version on another organisation's model", "/models/" + foreignModel + "/versions", version},
		{"version on an unknown model", "/models/" + uuid.NewV7().String() + "/versions", version},
		{"version on a deleted model", "/models/" + deletedModel + "/versions", version},
		{"version on a malformed model", "/models/not-a-uuid/versions", version},
		{"build on another model's version", "/models/" + modelID + "/versions/" + otherModelsVersion.ID + "/builds", buildRequest(newArchive())},
		{"build on another organisation's version", "/models/" + foreignModel + "/versions/" + foreignVersion.ID + "/builds", buildRequest(newArchive())},
		{"build on a malformed version", "/models/" + modelID + "/versions/not-a-uuid/builds", buildRequest(newArchive())},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPost, server.URL+tt.path, other.key, tt.body)

			wantStatus(t, res, http.StatusNotFound)
		})
	}
}

func TestOtherOrganisationsMisplacedOrMalformedIDsAnswerLikeMissingOnes(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t), newTenant(t)
	modelID := newModel(t, server, owner.key, "detector")
	stored := createVersion(t, server, owner.key, modelID, "v1")
	sibling := createVersion(t, server, owner.key, modelID, "v2")
	otherModelID := newModel(t, server, owner.key, "classifier")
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
	builds, missingBuilds := "/models/"+modelID+"/versions/"+stored.ID+"/builds/", "/models/"+modelID+"/versions/"+stored.ID+"/builds/"+missing
	var buildAnswers []answer
	for _, route := range []struct{ name, method, id, suffix string }{
		{"fetch", http.MethodGet, storedBuild.ID, "/file"},
		{"delete", http.MethodDelete, storedBuild.ID, ""},
		{"read the upload of", http.MethodGet, pendingBuild.ID, "/upload"},
		{"cancel the upload of", http.MethodDelete, pendingBuild.ID, "/upload"},
	} {
		buildAnswers = append(buildAnswers,
			answer{route.name + " another organisation's build", other.key, route.method, builds + route.id + route.suffix, "/models/" + missing + "/versions/" + missing + "/builds/" + missing + route.suffix},
			answer{route.name + " a build under another version", owner.key, route.method, "/models/" + modelID + "/versions/" + sibling.ID + "/builds/" + route.id + route.suffix, missingBuilds + route.suffix},
			answer{route.name + " a build under another model", owner.key, route.method, "/models/" + otherModelID + "/versions/" + stored.ID + "/builds/" + route.id + route.suffix, missingBuilds + route.suffix},
			answer{route.name + " a malformed build", owner.key, route.method, builds + "not-a-uuid" + route.suffix, missingBuilds + route.suffix},
		)
	}
	tests := append([]answer{
		{"read another organisation's model", other.key, http.MethodGet, "/models/" + modelID, "/models/" + missing},
		{"read a malformed model", owner.key, http.MethodGet, "/models/not-a-uuid", "/models/" + missing},
		{"list another organisation's versions", other.key, http.MethodGet, "/models/" + modelID + "/versions", "/models/" + missing + "/versions"},
		{"read another organisation's version", other.key, http.MethodGet, "/models/" + modelID + "/versions/" + stored.ID, "/models/" + missing + "/versions/" + missing},
		{"delete another organisation's version", other.key, http.MethodDelete, "/models/" + modelID + "/versions/" + stored.ID, "/models/" + missing + "/versions/" + missing},
		{"list the versions of a malformed model", owner.key, http.MethodGet, "/models/not-a-uuid/versions", "/models/" + missing + "/versions"},
		{"read a malformed version", owner.key, http.MethodGet, "/models/" + modelID + "/versions/not-a-uuid", "/models/" + modelID + "/versions/" + missing},
		{"delete a malformed version", owner.key, http.MethodDelete, "/models/" + modelID + "/versions/not-a-uuid", "/models/" + modelID + "/versions/" + missing},
		{"read a version under another model", owner.key, http.MethodGet, "/models/" + otherModelID + "/versions/" + stored.ID, "/models/" + modelID + "/versions/" + missing},
		{"delete a version under another model", owner.key, http.MethodDelete, "/models/" + otherModelID + "/versions/" + stored.ID, "/models/" + modelID + "/versions/" + missing},
	}, buildAnswers...)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := call(t, tt.method, server.URL+tt.path, tt.key, nil)
			want := call(t, tt.method, server.URL+tt.missing, tt.key, nil)

			if got.status != http.StatusNotFound || got.status != want.status || !bytes.Equal(got.body, want.body) {
				t.Fatalf("answer = %d %s, want 404 like the missing one's %d %s", got.status, got.body, want.status, want.body)
			}
		})
	}
	wantStatus(t, call(t, http.MethodGet, versionURL(server, modelID, stored.ID), owner.key, nil), http.StatusOK)
	wantStatus(t, call(t, http.MethodGet, server.URL+builds+storedBuild.ID+"/file", owner.key, nil), http.StatusOK)
	wantStatus(t, call(t, http.MethodGet, server.URL+builds+pendingBuild.ID+"/upload", owner.key, nil), http.StatusOK)
}
