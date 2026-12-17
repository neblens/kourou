package api

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/neblens/kourou/core/domain/model"
)

func wantFormats() model.Formats {
	uploads := map[string][]string{}
	for _, runtime := range runtimes {
		uploads[runtime] = quantizations
	}
	return model.Formats{Uploads: uploads}
}

func TestFormatsListTheSameUploadRuntimesAndQuantizationsForEveryOrganization(t *testing.T) {
	server := newServer(t)

	for _, org := range []tenant{newTenant(t), newTenant(t)} {
		res := call(t, http.MethodGet, server.URL+"/v1/formats", org.key, nil)

		wantStatus(t, res, http.StatusOK)
		if got := decode[model.Formats](t, res); !reflect.DeepEqual(got, wantFormats()) {
			t.Fatalf("formats = %v, want %v", got, wantFormats())
		}
	}
}

func TestFormatsWithoutAKeyAreRefused(t *testing.T) {
	res := call(t, http.MethodGet, newServer(t).URL+"/v1/formats", "", nil)

	if res.status != http.StatusUnauthorized || len(res.body) != 0 {
		t.Fatalf("answer = %d %q, want 401 with an empty body", res.status, res.body)
	}
}
