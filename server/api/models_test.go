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

func TestVersionIsListedOnlyOnceItsArchiveIsStored(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	archive := bigArchive(t, 6*mib)
	links := startUpload(t, server, org.key, modelID, "v1", archive)

	wantStatus(t, chunk(t, server, links.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)
	if versions := listVersions(t, server, org.key, modelID); len(versions) != 0 {
		t.Fatalf("versions after the first chunk = %+v, want none", versions)
	}
	res := chunk(t, server, links.URL, 5*mib, len(archive), archive[5*mib:])

	wantStatus(t, res, http.StatusCreated)
	stored := decode[model.Version](t, res)
	want := model.Version{ID: links.ID, Name: "v1", Size: int64(len(archive)), SHA256: checksum(archive), CreatedAt: stored.CreatedAt}
	if stored != want {
		t.Fatalf("stored = %+v, want %+v", stored, want)
	}
	listed := []map[string]any{{"id": want.ID, "name": want.Name, "size": float64(want.Size), "sha256": want.SHA256, "created_at": want.CreatedAt.Format(time.RFC3339Nano)}}
	if versions := decode[[]map[string]any](t, call(t, http.MethodGet, server.URL+"/models/"+modelID+"/versions", org.key, nil)); !reflect.DeepEqual(versions, listed) {
		t.Fatalf("versions = %+v, want %+v", versions, listed)
	}
}

func TestNamesAreNotUnique(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	firstModel := registerModel(t, server, org.key, "detector")
	secondModel := registerModel(t, server, org.key, "detector")

	first := upload(t, server, org.key, firstModel.ID, "v1", newArchive())
	second := upload(t, server, org.key, firstModel.ID, "v1", newArchive())

	if models := decode[[]model.Model](t, call(t, http.MethodGet, server.URL+"/models", org.key, nil)); !reflect.DeepEqual(models, []model.Model{firstModel, secondModel}) {
		t.Fatalf("models = %+v, want [%+v %+v]", models, firstModel, secondModel)
	}
	if versions := listVersions(t, server, org.key, firstModel.ID); !reflect.DeepEqual(versions, []model.Version{first, second}) {
		t.Fatalf("versions = %+v, want [%+v %+v]", versions, first, second)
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
	for _, kind := range fileKinds {
		t.Run(kind.name, func(t *testing.T) {
			tg := kind.target(t, server, org)
			archive := newArchive()
			stored := decode[struct{ ID string }](t, tg.upload(t, server, org.key, archive))

			got := call(t, http.MethodGet, tg.fileURL(stored.ID), org.key, nil)

			wantStatus(t, got, http.StatusOK)
			if !bytes.Equal(got.body, archive) || got.header.Get("Kourou-Sha256") != checksum(archive) || got.header.Get("Content-Length") != strconv.Itoa(len(archive)) {
				t.Fatalf("file = %q (sha %s, length %s), want %q (sha %s, length %d)", got.body, got.header.Get("Kourou-Sha256"), got.header.Get("Content-Length"), archive, checksum(archive), len(archive))
			}
		})
	}
}

func TestDeletedVersionIsGone(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	kept := upload(t, server, org.key, modelID, "kept", newArchive())
	deleted := upload(t, server, org.key, modelID, "deleted", newArchive())

	wantStatus(t, call(t, http.MethodDelete, server.URL+"/models/"+modelID+"/versions/"+deleted.ID, org.key, nil), http.StatusNoContent)
	drain(t)

	wantEmptyBucket(t, versionPrefix(org, deleted.ID))
	wantStatus(t, call(t, http.MethodGet, archiveURL(server, modelID, deleted.ID), org.key, nil), http.StatusNotFound)
	wantStatus(t, call(t, http.MethodDelete, server.URL+"/models/"+modelID+"/versions/"+deleted.ID, org.key, nil), http.StatusNotFound)
	if versions := listVersions(t, server, org.key, modelID); !reflect.DeepEqual(versions, []model.Version{kept}) {
		t.Fatalf("versions = %+v, want only [%+v]", versions, kept)
	}
}

func TestPutOfAStoredFileIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	archive := newArchive()
	links := startUpload(t, server, org.key, modelID, "v1", archive)
	wantStatus(t, put(t, server, links.URL, archive), http.StatusCreated)

	res := put(t, server, links.URL, newArchive())

	wantStatus(t, res, http.StatusConflict)
	if got := call(t, http.MethodGet, archiveURL(server, modelID, links.ID), org.key, nil); !bytes.Equal(got.body, archive) {
		t.Fatalf("archive = %q, want %q", got.body, archive)
	}
}

func TestConcurrentPutsOfOneFileStoreOne(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	archive := newArchive()
	links := startUpload(t, server, org.key, modelID, "v1", archive)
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
	builds := versions + "/" + upload(t, server, org.key, modelID, "v1", newArchive()).ID + "/builds"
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
		{"version name", versions, with(startRequest("v1", newArchive()), "name", ""), "invalid request: name must be 1 to 64 characters, with no control character or surrounding space"},
		{"checksum", versions, with(startRequest("v1", newArchive()), "sha256", "abc"), "invalid upload: checksum must be 64 hex characters of SHA-256"},
		{"size under 1 byte", versions, with(startRequest("v1", newArchive()), "size", 0), "invalid upload: size must be at least 1 byte"},
		{"two-file field", versions, with(startRequest("v1", newArchive()), "weights_sha256", checksum(newArchive())), "invalid request: expected a JSON object with only the documented fields"},
		{"upload lifetime under 1 hour", versions, with(startRequest("v1", newArchive()), "upload_lifetime", 3599), "invalid upload: upload lifetime must be 3600 to 2592000 seconds"},
		{"upload lifetime over 30 days", versions, with(startRequest("v1", newArchive()), "upload_lifetime", 2592001), "invalid upload: upload lifetime must be 3600 to 2592000 seconds"},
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

func TestStartingAnUploadOnAMissingModelOrAnUnstoredVersionIsNotFound(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t), newTenant(t)
	foreignModel := newModel(t, server, owner.key, "detector")
	foreignVersion := upload(t, server, owner.key, foreignModel, "v1", newArchive())
	modelID, otherModelID := newModel(t, server, other.key, "detector"), newModel(t, server, other.key, "classifier")
	uploading := startUpload(t, server, other.key, modelID, "v1", newArchive())
	otherModelsVersion := upload(t, server, other.key, otherModelID, "v1", newArchive())
	tests := []struct {
		name string
		path string
		body map[string]any
	}{
		{"version on another organisation's model", "/models/" + foreignModel + "/versions", startRequest("v1", newArchive())},
		{"version on an unknown model", "/models/" + uuid.NewV7().String() + "/versions", startRequest("v1", newArchive())},
		{"version on a malformed model", "/models/not-a-uuid/versions", startRequest("v1", newArchive())},
		{"build on a version still uploading", "/models/" + modelID + "/versions/" + uploading.ID + "/builds", buildRequest(newArchive())},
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
	stored := upload(t, server, owner.key, modelID, "v1", newArchive())
	pending := startUpload(t, server, owner.key, modelID, "v2", newArchive())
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
			answer{route.name + " a build under another version", owner.key, route.method, "/models/" + modelID + "/versions/" + pending.ID + "/builds/" + route.id + route.suffix, missingBuilds + route.suffix},
			answer{route.name + " a build under another model", owner.key, route.method, "/models/" + otherModelID + "/versions/" + stored.ID + "/builds/" + route.id + route.suffix, missingBuilds + route.suffix},
			answer{route.name + " a malformed build", owner.key, route.method, builds + "not-a-uuid" + route.suffix, missingBuilds + route.suffix},
		)
	}
	tests := append([]answer{
		{"read another organisation's model", other.key, http.MethodGet, "/models/" + modelID, "/models/" + missing},
		{"read a malformed model", owner.key, http.MethodGet, "/models/not-a-uuid", "/models/" + missing},
		{"fetch another organisation's", other.key, http.MethodGet, "/models/" + modelID + "/versions/" + stored.ID + "/archive", "/models/" + missing + "/versions/" + missing + "/archive"},
		{"list another organisation's", other.key, http.MethodGet, "/models/" + modelID + "/versions", "/models/" + missing + "/versions"},
		{"delete another organisation's", other.key, http.MethodDelete, "/models/" + modelID + "/versions/" + stored.ID, "/models/" + missing + "/versions/" + missing},
		{"read another organisation's upload", other.key, http.MethodGet, "/models/" + modelID + "/versions/" + pending.ID + "/upload", "/models/" + missing + "/versions/" + missing + "/upload"},
		{"cancel another organisation's upload", other.key, http.MethodDelete, "/models/" + modelID + "/versions/" + pending.ID + "/upload", "/models/" + missing + "/versions/" + missing + "/upload"},
		{"fetch a malformed version", owner.key, http.MethodGet, "/models/" + modelID + "/versions/not-a-uuid/archive", "/models/" + modelID + "/versions/" + missing + "/archive"},
		{"list a malformed model", owner.key, http.MethodGet, "/models/not-a-uuid/versions", "/models/" + missing + "/versions"},
		{"delete a malformed version", owner.key, http.MethodDelete, "/models/" + modelID + "/versions/not-a-uuid", "/models/" + modelID + "/versions/" + missing},
		{"fetch a version under another model", owner.key, http.MethodGet, "/models/" + otherModelID + "/versions/" + stored.ID + "/archive", "/models/" + modelID + "/versions/" + missing + "/archive"},
		{"delete a version under another model", owner.key, http.MethodDelete, "/models/" + otherModelID + "/versions/" + stored.ID, "/models/" + modelID + "/versions/" + missing},
		{"list another organisation's builds", other.key, http.MethodGet, "/models/" + modelID + "/versions/" + stored.ID + "/builds", "/models/" + missing + "/versions/" + missing + "/builds"},
		{"list the builds of a malformed version", owner.key, http.MethodGet, "/models/" + modelID + "/versions/not-a-uuid/builds", "/models/" + modelID + "/versions/" + missing + "/builds"},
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
	wantStatus(t, call(t, http.MethodGet, archiveURL(server, modelID, stored.ID), owner.key, nil), http.StatusOK)
	wantStatus(t, call(t, http.MethodGet, server.URL+"/models/"+modelID+"/versions/"+pending.ID+"/upload", owner.key, nil), http.StatusOK)
	wantStatus(t, call(t, http.MethodGet, server.URL+builds+storedBuild.ID+"/file", owner.key, nil), http.StatusOK)
	wantStatus(t, call(t, http.MethodGet, server.URL+builds+pendingBuild.ID+"/upload", owner.key, nil), http.StatusOK)
}
