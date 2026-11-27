package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/domain/model"
)

func profilesURL(server *httptest.Server, modelID string) string {
	return modelURL(server, modelID) + "/profiles"
}

func buildsURL(server *httptest.Server, modelID, versionID string) string {
	return server.URL + "/models/" + modelID + "/versions/" + versionID + "/builds"
}

func createProfile(t *testing.T, server *httptest.Server, key, modelID string, body map[string]string) model.Profile {
	t.Helper()
	res := call(t, http.MethodPost, profilesURL(server, modelID), key, body)
	wantStatus(t, res, http.StatusCreated)
	return decode[model.Profile](t, res)
}

func listProfiles(t *testing.T, server *httptest.Server, key, modelID string) []model.Profile {
	t.Helper()
	res := call(t, http.MethodGet, profilesURL(server, modelID), key, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[[]model.Profile](t, res)
}

func listBuilds(t *testing.T, server *httptest.Server, key, modelID, versionID string) []model.Build {
	t.Helper()
	res := call(t, http.MethodGet, buildsURL(server, modelID, versionID), key, nil)
	wantStatus(t, res, http.StatusOK)
	builds := decode[[]model.Build](t, res)
	for i := range builds {
		builds[i].ID, builds[i].CreatedAt = "", time.Time{}
	}
	return builds
}

func acceptedVersion(t *testing.T, server *httptest.Server, key, modelID string) model.Version {
	t.Helper()
	stored := upload(t, server, key, modelID, "v1", newArchive())
	jobs := t.TempDir()
	drainChecks(t, testConfig.Jobs, jobs, &testRunner{jobs: jobs})
	return stored
}

func TestSavedProfilesAreListedByNameThenCreationInFp32ByDefault(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	phone := createProfile(t, server, org.key, modelID, map[string]string{"name": "phone", "runtime": "litert", "quantization": "int8"})
	edge := createProfile(t, server, org.key, modelID, map[string]string{"name": "edge", "runtime": "onnxruntime"})
	edgeHalf := createProfile(t, server, org.key, modelID, map[string]string{"name": "edge", "runtime": "onnxruntime", "quantization": "fp16"})

	got := listProfiles(t, server, org.key, modelID)

	if want := []model.Profile{edge, edgeHalf, phone}; !reflect.DeepEqual(got, want) {
		t.Fatalf("profiles = %+v, want %+v", got, want)
	}
	if edge.Quantization != "fp32" {
		t.Fatalf("quantization = %q, want fp32 when none is given", edge.Quantization)
	}
}

func TestInvalidProfilesAreRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	runtimeRule := "invalid profile: runtime must be one of onnxruntime, litert, executorch"
	quantizationRule := "invalid profile: quantization must be one of fp32, fp16, int8, int4"
	tests := []struct {
		name   string
		body   map[string]string
		reason string
	}{
		{"unsupported runtime", map[string]string{"name": "edge", "runtime": "tensorrt"}, runtimeRule},
		{"no runtime", map[string]string{"name": "edge"}, runtimeRule},
		{"unsupported quantization", map[string]string{"name": "edge", "runtime": "litert", "quantization": "int2"}, quantizationRule},
		{"empty name", map[string]string{"name": "", "runtime": "litert"}, "invalid request: name must be 1 to 64 characters, with no control character or surrounding space"},
		{"unknown field", map[string]string{"name": "edge", "runtime": "litert", "input_size": "224"}, "invalid request: expected a JSON object with only the documented fields"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPost, profilesURL(server, modelID), org.key, tt.body)

			wantStatus(t, res, http.StatusBadRequest)
			if reason := decode[struct{ Error string }](t, res).Error; reason != tt.reason {
				t.Fatalf("reason = %q, want %q", reason, tt.reason)
			}
		})
	}
	if got := listProfiles(t, server, org.key, modelID); len(got) != 0 {
		t.Fatalf("profiles = %+v, want none saved", got)
	}
}

func TestSecondProfileWithTheSameRuntimeAndQuantizationOnAModelIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID, otherModelID := newModel(t, server, org.key, "detector"), newModel(t, server, org.key, "classifier")
	first := createProfile(t, server, org.key, modelID, map[string]string{"name": "edge", "runtime": "litert"})

	again := call(t, http.MethodPost, profilesURL(server, modelID), org.key, map[string]string{"name": "phone", "runtime": "litert", "quantization": "fp32"})
	other := call(t, http.MethodPost, profilesURL(server, otherModelID), org.key, map[string]string{"name": "edge", "runtime": "litert"})

	wantStatus(t, again, http.StatusConflict)
	wantStatus(t, other, http.StatusCreated)
	if got := listProfiles(t, server, org.key, modelID); !reflect.DeepEqual(got, []model.Profile{first}) {
		t.Fatalf("profiles = %+v, want only %+v", got, first)
	}
}

func TestAnotherOrganisationsModelVersionOrProfileIsNotFound(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t, server), newTenant(t, server)
	modelID := newModel(t, server, owner.key, "detector")
	profile := createProfile(t, server, owner.key, modelID, map[string]string{"name": "edge", "runtime": "litert"})
	stored := acceptedVersion(t, server, owner.key, modelID)
	otherModelID := newModel(t, server, owner.key, "classifier")
	missing := uuid.NewV7().String()
	body := map[string]string{"name": "phone", "runtime": "onnxruntime"}
	tests := []struct {
		name    string
		key     string
		method  string
		url     string
		missing string
		body    any
	}{
		{"create on another organisation's model", other.key, http.MethodPost, profilesURL(server, modelID), profilesURL(server, missing), body},
		{"list another organisation's", other.key, http.MethodGet, profilesURL(server, modelID), profilesURL(server, missing), nil},
		{"delete another organisation's", other.key, http.MethodDelete, profilesURL(server, modelID) + "/" + profile.ID, profilesURL(server, missing) + "/" + missing, nil},
		{"builds of another organisation's version", other.key, http.MethodGet, buildsURL(server, modelID, stored.ID), buildsURL(server, missing, missing), nil},
		{"delete a profile under another model", owner.key, http.MethodDelete, profilesURL(server, otherModelID) + "/" + profile.ID, profilesURL(server, otherModelID) + "/" + missing, nil},
		{"builds of a version under another model", owner.key, http.MethodGet, buildsURL(server, otherModelID, stored.ID), buildsURL(server, otherModelID, missing), nil},
		{"create on a malformed model", owner.key, http.MethodPost, profilesURL(server, "not-a-uuid"), profilesURL(server, missing), body},
		{"list a malformed model", owner.key, http.MethodGet, profilesURL(server, "not-a-uuid"), profilesURL(server, missing), nil},
		{"delete a malformed profile", owner.key, http.MethodDelete, profilesURL(server, modelID) + "/not-a-uuid", profilesURL(server, modelID) + "/" + missing, nil},
		{"builds of a malformed version", owner.key, http.MethodGet, buildsURL(server, modelID, "not-a-uuid"), buildsURL(server, modelID, missing), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := call(t, tt.method, tt.url, tt.key, tt.body)
			want := call(t, tt.method, tt.missing, tt.key, tt.body)

			if got.status != http.StatusNotFound || got.status != want.status || !bytes.Equal(got.body, want.body) {
				t.Fatalf("answer = %d %s, want 404 like the missing one's %d %s", got.status, got.body, want.status, want.body)
			}
		})
	}
	if got := listProfiles(t, server, owner.key, modelID); !reflect.DeepEqual(got, []model.Profile{profile}) {
		t.Fatalf("owner's profiles = %+v, want only %+v", got, profile)
	}
}

func TestAcceptedVersionGetsOnePendingBuildPerProfileAndARefusedOneNone(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	edge := createProfile(t, server, org.key, modelID, map[string]string{"name": "edge", "runtime": "onnxruntime", "quantization": "int8"})
	phone := createProfile(t, server, org.key, modelID, map[string]string{"name": "phone", "runtime": "litert"})
	jobs := t.TempDir()
	refusedArchive := newArchive()
	accepted := upload(t, server, org.key, modelID, "v1", newArchive())
	refused := upload(t, server, org.key, modelID, "v2", refusedArchive)

	drainChecks(t, testConfig.Jobs, jobs, &testRunner{jobs: jobs, runs: map[string]runFunc{checksum(refusedArchive): answer(jobs, `{"state":"refused","reason":"bad"}`, nil)}})

	want := []model.Build{
		{Runtime: "litert", Quantization: "fp32", ProfileID: &phone.ID, State: model.BuildPending},
		{Runtime: "onnxruntime", Quantization: "int8", ProfileID: &edge.ID, State: model.BuildPending},
	}
	if got := listBuilds(t, server, org.key, modelID, accepted.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("accepted version's builds = %+v, want %+v", got, want)
	}
	if got := listBuilds(t, server, org.key, modelID, refused.ID); len(got) != 0 {
		t.Fatalf("refused version's builds = %+v, want none", got)
	}
}

func TestProfileSetAfterAVersionIsAcceptedDoesNotBuildIt(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	stored := acceptedVersion(t, server, org.key, modelID)

	createProfile(t, server, org.key, modelID, map[string]string{"name": "edge", "runtime": "litert"})

	if got := listBuilds(t, server, org.key, modelID, stored.ID); len(got) != 0 {
		t.Fatalf("builds = %+v, want none", got)
	}
}

func TestRemovedProfileKeepsItsBuilds(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	profile := createProfile(t, server, org.key, modelID, map[string]string{"name": "edge", "runtime": "executorch", "quantization": "int4"})
	stored := acceptedVersion(t, server, org.key, modelID)
	profileURL := profilesURL(server, modelID) + "/" + profile.ID

	removed := call(t, http.MethodDelete, profileURL, org.key, nil)
	again := call(t, http.MethodDelete, profileURL, org.key, nil)

	wantStatus(t, removed, http.StatusNoContent)
	wantStatus(t, again, http.StatusNotFound)
	if got := listProfiles(t, server, org.key, modelID); len(got) != 0 {
		t.Fatalf("profiles = %+v, want none", got)
	}
	want := []model.Build{{Runtime: "executorch", Quantization: "int4", State: model.BuildPending}}
	if got := listBuilds(t, server, org.key, modelID, stored.ID); !reflect.DeepEqual(got, want) {
		t.Fatalf("builds = %+v, want %+v", got, want)
	}
}

func TestVersionAndModelWithProfilesAndBuildsAreDeleted(t *testing.T) {
	server := newServer(t)
	org := newTenant(t, server)
	modelID := newModel(t, server, org.key, "detector")
	createProfile(t, server, org.key, modelID, map[string]string{"name": "edge", "runtime": "litert"})
	deleted := acceptedVersion(t, server, org.key, modelID)
	acceptedVersion(t, server, org.key, modelID)

	versionRes := call(t, http.MethodDelete, server.URL+"/models/"+modelID+"/versions/"+deleted.ID, org.key, nil)
	buildsRes := call(t, http.MethodGet, buildsURL(server, modelID, deleted.ID), org.key, nil)
	modelRes := call(t, http.MethodDelete, modelURL(server, modelID), org.key, nil)

	wantStatus(t, versionRes, http.StatusNoContent)
	wantStatus(t, buildsRes, http.StatusNotFound)
	wantStatus(t, modelRes, http.StatusNoContent)
}
