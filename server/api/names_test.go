package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/neblens/kourou/core/domain/model"
)

const (
	invalidModelName   = "invalid name: model name must be 1 to 64 characters of A-Z, a-z, 0-9, space, '_' or '-', with at least one letter or digit"
	invalidVersionName = "invalid name: version name must be 1 to 64 characters of A-Z, a-z, 0-9, '.' or '-'"
)

func wantRefusal(t *testing.T, res response, status int, reason string) {
	t.Helper()
	wantStatus(t, res, status)
	if got := decode[struct{ Error string }](t, res).Error; got != reason {
		t.Fatalf("reason = %q, want %q", got, reason)
	}
}

func TestModelNamesOfLettersDigitsSpacesUnderscoresAndHyphensAreAccepted(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{"one letter", "a", "a"},
		{"space", "Object Detector", "Object Detector"},
		{"underscore and hyphen", "detector_v2-final", "detector_v2-final"},
		{"64 characters", strings.Repeat("A", 64), strings.Repeat("A", 64)},
		{"surrounding spaces trimmed", " My Model ", "My Model"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := registerModel(t, server, org.key, tt.value).Name; got != tt.want {
				t.Fatalf("name = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestInvalidModelNamesAreRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tests := []struct {
		name  string
		value string
	}{
		{"empty", ""},
		{"only spaces", "   "},
		{"dot", "detector.v1"},
		{"slash", "detectors/v1"},
		{"accented letter", "modèle"},
		{"emoji", "detector 🚀"},
		{"only separators", "_ -"},
		{"65 characters", strings.Repeat("a", 65)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPost, server.URL+"/models", org.key, map[string]any{"name": tt.value, "builds": everyBuild()})

			wantRefusal(t, res, http.StatusBadRequest, invalidModelName)
		})
	}
}

func TestModelNamesSharingASlugCollideInOneOrganisation(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	registerModel(t, server, org.key, "my-model")
	for _, name := range []string{"My Model", "my_model", "my--model", "MY MODEL", "_my model-", " My Model "} {
		t.Run(name, func(t *testing.T) {
			res := call(t, http.MethodPost, server.URL+"/models", org.key, map[string]any{"name": name, "builds": everyBuild()})

			wantRefusal(t, res, http.StatusConflict, model.ErrModelNameTaken.Error())
		})
	}
}

func TestAnotherOrganisationMayReuseAModelName(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t), newTenant(t)
	registerModel(t, server, owner.key, "detector")

	registerModel(t, server, other.key, "detector")
}

func TestADeletedModelFreesItsName(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	deleted := newModel(t, server, org.key, "detector")
	wantStatus(t, call(t, http.MethodDelete, modelURL(server, deleted), org.key, nil), http.StatusNoContent)

	registerModel(t, server, org.key, "detector")
}

func TestConcurrentCreatesOfCollidingModelNamesStoreOne(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	names := []string{"my model", "my_model", "My-Model", "MY MODEL"}
	requests := make([]*http.Request, len(names))
	for i, name := range names {
		requests[i] = request(t, http.MethodPost, server.URL+"/models", org.key, map[string]any{"name": name, "builds": everyBuild()})
	}
	statuses := make([]int, len(names))
	errs := make([]error, len(names))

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
	if want := []int{http.StatusCreated, http.StatusConflict, http.StatusConflict, http.StatusConflict}; !slices.Equal(statuses, want) {
		t.Fatalf("statuses = %v, want %v", statuses, want)
	}
	if models := decode[[]model.Model](t, call(t, http.MethodGet, server.URL+"/models", org.key, nil)); len(models) != 1 {
		t.Fatalf("models = %+v, want exactly one", models)
	}
}

func TestVersionNamesOfLettersDigitsDotsAndHyphensAreAccepted(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{"dots", "0.9.1", "0.9.1"},
		{"letter and digit", "v1", "v1"},
		{"hyphens", "2026-12-rc1", "2026-12-rc1"},
		{"case kept", "1.0-RC1", "1.0-RC1"},
		{"surrounding spaces trimmed", " 1.2.0 ", "1.2.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := createVersion(t, server, org.key, modelID, tt.value).Name; got != tt.want {
				t.Fatalf("name = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestInvalidVersionNamesAreRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	tests := []struct {
		name  string
		value string
	}{
		{"space", "v1 rc"},
		{"underscore", "v1_rc"},
		{"slash", "v1/rc"},
		{"empty", ""},
		{"65 characters", strings.Repeat("1", 65)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPost, versionsURL(server, modelID), org.key, map[string]string{"name": tt.value})

			wantRefusal(t, res, http.StatusBadRequest, invalidVersionName)
		})
	}
}

func TestVersionNameTakenInItsModelIgnoringCaseIsAConflict(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tests := []struct {
		name     string
		existing string
		value    string
	}{
		{"same name", "v1", "v1"},
		{"other case", "1.0-RC1", "1.0-rc1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			modelID := newModel(t, server, org.key, tt.name)
			createVersion(t, server, org.key, modelID, tt.existing)

			res := call(t, http.MethodPost, versionsURL(server, modelID), org.key, map[string]string{"name": tt.value})

			wantRefusal(t, res, http.StatusConflict, model.ErrVersionNameTaken.Error())
		})
	}
}

func TestAnotherModelMayReuseAVersionName(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	createVersion(t, server, org.key, newModel(t, server, org.key, "detector"), "v1")

	createVersion(t, server, org.key, newModel(t, server, org.key, "classifier"), "v1")
}

func TestADeletedVersionFreesItsName(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	deleted := createVersion(t, server, org.key, modelID, "v1")
	wantStatus(t, call(t, http.MethodDelete, versionURL(server, modelID, deleted.ID), org.key, nil), http.StatusNoContent)

	createVersion(t, server, org.key, modelID, "v1")
}
