package api

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"reflect"
	"testing"
	"uuid"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
)

func tinyModel(t *testing.T, image string) []byte {
	t.Helper()
	script, err := os.Open("testdata/tiny_bert.py")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = script.Close() }()
	var stderr bytes.Buffer
	cmd := exec.Command("docker", "run", "--rm", "-i", "-e", "HF_HOME=/tmp", "--entrypoint", "python3", image, "-")
	cmd.Stdin, cmd.Stderr = script, &stderr
	archive, err := cmd.Output()
	if err != nil {
		t.Fatalf("build tiny model: %v: %s", err, stderr.Bytes())
	}
	return archive
}

func buildID(t *testing.T, server *httptest.Server, key, modelID, versionID string) string {
	t.Helper()
	res := call(t, http.MethodGet, buildsURL(server, modelID, versionID), key, nil)
	wantStatus(t, res, http.StatusOK)
	builds := decode[[]struct{ ID string }](t, res)
	if len(builds) != 1 {
		t.Fatalf("builds = %+v, want one", builds)
	}
	return builds[0].ID
}

func TestAcceptedVersionIsExportedByTheDockerBackend(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	profile := createProfile(t, server, org.key, modelID, map[string]string{"name": "edge", "runtime": "onnxruntime"})
	image, jobs := cmp.Or(os.Getenv("EXPORT_IMAGE"), "kourou-export-onnxruntime"), t.TempDir()
	backend := dockerImage(t, image, jobs)
	stored := upload(t, server, org.key, modelID, "v1", tinyModel(t, image))
	checks := t.TempDir()
	drainChecks(t, testConfig.Jobs, checks, &testRunner{jobs: checks})
	payload, err := json.Marshal(model.ExportRequest{BuildID: buildID(t, server, org.key, modelID, stored.ID)})
	if err != nil {
		t.Fatal(err)
	}

	err = model.ExportModel(testConfig.Models, testConfig.Storage, backend, jobs)(context.Background(), job.Job{ID: uuid.NewV7().String(), OrganisationID: org.id, Kind: model.KindExportModel, Payload: payload})

	builds := listBuilds(t, server, org.key, modelID, stored.ID)
	if err != nil || len(builds) != 1 {
		t.Fatalf("export = %v with builds %+v, want one", err, builds)
	}
	got := builds[0]
	want := model.Build{VersionID: stored.ID, Runtime: "onnxruntime", Quantization: "fp32", ProfileID: &profile.ID, State: model.BuildReady, Size: got.Size, SHA256: got.SHA256}
	if got.Size == 0 || len(got.SHA256) != 64 || !reflect.DeepEqual(got, want) {
		t.Fatalf("build = %+v, want %+v with a size and a SHA-256", got, want)
	}
}
