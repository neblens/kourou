package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
	"github.com/neblens/kourou/server/common/web"
)

func tagURL(server *httptest.Server, modelID, key string) string {
	return server.URL + "/v1/models/" + modelID + "/tags/" + url.PathEscape(key)
}

func setTag(t *testing.T, server *httptest.Server, apiKey, modelID, key, value string) {
	t.Helper()
	wantStatus(t, call(t, http.MethodPut, tagURL(server, modelID, key), apiKey, map[string]string{"value": value}), http.StatusNoContent)
}

func tagStorageURL(server *httptest.Server, key, value string) string {
	return server.URL + "/v1/tags/" + url.PathEscape(key) + "/" + url.PathEscape(value)
}

func keyStorage(t *testing.T, server *httptest.Server, apiKey, key string) model.KeyStorage {
	t.Helper()
	res := call(t, http.MethodGet, keyStorageURL(server, key), apiKey, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[model.KeyStorage](t, res)
}

func tagStorage(t *testing.T, server *httptest.Server, apiKey, key, value string) model.TagStorage {
	t.Helper()
	res := call(t, http.MethodGet, tagStorageURL(server, key, value), apiKey, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[model.TagStorage](t, res)
}

func modelsTagged(t *testing.T, server *httptest.Server, apiKey, tag string) []model.Model {
	t.Helper()
	res := call(t, http.MethodGet, server.URL+"/v1/models?"+url.Values{"tag": {tag}}.Encode(), apiKey, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[web.Page[model.Model]](t, res).Items
}

func sizeOf(archive []byte) int64 {
	return int64(len(archive))
}

func wantKeyStorage(t *testing.T, got, want model.KeyStorage) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("key storage = %+v, want %+v", got, want)
	}
}

func TestTagStorageFollowsEachStoredBuild(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	first, second := newArchive(), newArchive()
	storeBuild(t, server, org, modelID, first)
	setTag(t, server, org.key, modelID, "project", "acme")

	before := keyStorage(t, server, org.key, "project")
	storeBuild(t, server, org, modelID, second)
	after := keyStorage(t, server, org.key, "project")

	wantKeyStorage(t, before, model.KeyStorage{Key: "project", Values: []model.TagUsage{{Value: "acme", UsedStorage: sizeOf(first), StorageLimit: organization.Unlimited, DownloadLimit: organization.Unlimited, Months: thisMonth(sizeOf(first))}}})
	wantKeyStorage(t, after, model.KeyStorage{Key: "project", Values: []model.TagUsage{{Value: "acme", UsedStorage: sizeOf(first) + sizeOf(second), StorageLimit: organization.Unlimited, DownloadLimit: organization.Unlimited, Months: thisMonth(sizeOf(first) + sizeOf(second))}}})
}

func TestEveryModelFallsUnderExactlyOneValueOfAKeyOrUntagged(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a, b, c := newModel(t, server, org.key, "a"), newModel(t, server, org.key, "b"), newModel(t, server, org.key, "c")
	va, vb, vc := newArchive(), newArchive(), newArchive()
	storeBuild(t, server, org, a, va)
	storeBuild(t, server, org, b, vb)
	storeBuild(t, server, org, c, vc)
	setTag(t, server, org.key, a, "project", "acme")
	setTag(t, server, org.key, b, "project", "beta")

	project, unused := keyStorage(t, server, org.key, "project"), keyStorage(t, server, org.key, "site")

	wantKeyStorage(t, project, model.KeyStorage{Key: "project", Values: []model.TagUsage{{Value: "acme", UsedStorage: sizeOf(va), StorageLimit: organization.Unlimited, DownloadLimit: organization.Unlimited, Months: thisMonth(sizeOf(va))}, {Value: "beta", UsedStorage: sizeOf(vb), StorageLimit: organization.Unlimited, DownloadLimit: organization.Unlimited, Months: thisMonth(sizeOf(vb))}}, Untagged: sizeOf(vc)})
	wantKeyStorage(t, unused, model.KeyStorage{Key: "site", Values: []model.TagUsage{}, Untagged: sizeOf(va) + sizeOf(vb) + sizeOf(vc)})
}

func TestTagStorageListsEachTaggedModelWithItsShare(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a, b := newModel(t, server, org.key, "a"), newModel(t, server, org.key, "b")
	va := newArchive()
	storeBuild(t, server, org, a, va)
	setTag(t, server, org.key, a, "project", "acme")
	setTag(t, server, org.key, b, "project", "acme")

	got := tagStorage(t, server, org.key, "project", "acme")

	want := model.TagStorage{Key: "project", Value: "acme", UsedStorage: sizeOf(va), StorageLimit: -1, RemainingStorage: -1, DownloadLimit: -1, Models: []model.ModelUsage{{ID: a, Name: "a", UsedStorage: sizeOf(va)}, {ID: b, Name: "b", UsedStorage: 0}}, Months: thisMonth(sizeOf(va))}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tag storage = %+v, want %+v", got, want)
	}
}

func TestModelUnderTwoKeysCountsInFullUnderEach(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a := newModel(t, server, org.key, "a")
	va := newArchive()
	storeBuild(t, server, org, a, va)
	setTag(t, server, org.key, a, "project", "acme")
	setTag(t, server, org.key, a, "site", "lyon")

	project, site := tagStorage(t, server, org.key, "project", "acme"), tagStorage(t, server, org.key, "site", "lyon")

	models := []model.ModelUsage{{ID: a, Name: "a", UsedStorage: sizeOf(va)}}
	wantProject := model.TagStorage{Key: "project", Value: "acme", UsedStorage: sizeOf(va), StorageLimit: -1, RemainingStorage: -1, DownloadLimit: -1, Models: models, Months: thisMonth(sizeOf(va))}
	wantSite := model.TagStorage{Key: "site", Value: "lyon", UsedStorage: sizeOf(va), StorageLimit: -1, RemainingStorage: -1, DownloadLimit: -1, Models: models, Months: thisMonth(sizeOf(va))}
	if !reflect.DeepEqual(project, wantProject) || !reflect.DeepEqual(site, wantSite) {
		t.Fatalf("tag storages = %+v and %+v, want %+v and %+v", project, site, wantProject, wantSite)
	}
}

func TestSettingAKeyAgainReplacesItsValue(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a := registerModel(t, server, org.key, "a")
	setTag(t, server, org.key, a.ID, "project", "acme")

	setTag(t, server, org.key, a.ID, "project", "beta")
	setTag(t, server, org.key, a.ID, "project", "beta")

	a.Tags = map[string]string{"project": "beta"}
	if models := listModels(t, server, org.key); !reflect.DeepEqual(models, []model.Model{a}) {
		t.Fatalf("models = %+v, want [%+v]", models, a)
	}
	wantStatus(t, call(t, http.MethodGet, tagStorageURL(server, "project", "acme"), org.key, nil), http.StatusNotFound)
	if models := modelsTagged(t, server, org.key, "project=acme"); len(models) != 0 || models == nil {
		t.Fatalf("models tagged project=acme = %+v, want []", models)
	}
}

func TestRemovedTagLeavesTheModelUntagged(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a := newModel(t, server, org.key, "a")
	va := newArchive()
	storeBuild(t, server, org, a, va)
	setTag(t, server, org.key, a, "project", "acme")

	wantStatus(t, call(t, http.MethodDelete, tagURL(server, a, "project"), org.key, nil), http.StatusNoContent)
	wantStatus(t, call(t, http.MethodDelete, tagURL(server, a, "project"), org.key, nil), http.StatusNoContent)

	wantKeyStorage(t, keyStorage(t, server, org.key, "project"), model.KeyStorage{Key: "project", Values: []model.TagUsage{}, Untagged: sizeOf(va)})
	wantStatus(t, call(t, http.MethodGet, tagStorageURL(server, "project", "acme"), org.key, nil), http.StatusNotFound)
}

func TestUploadInProgressCountsItsDeclaredSizeUntilCanceled(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	setTag(t, server, org.key, tg.modelID, "project", "acme")
	stored := newArchive()
	tg.upload(t, server, org.key, stored)
	archive := bigArchive(t, 6*mib)
	uploads := []pendingUpload{tg.start(t, org.key, archive), tg.start(t, org.key, archive)}
	for _, links := range uploads {
		wantStatus(t, chunk(t, server, links.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)
	}

	uploading := tagStorage(t, server, org.key, "project", "acme").UsedStorage
	for _, links := range uploads {
		wantStatus(t, call(t, http.MethodDelete, tg.uploadURL(links.ID), org.key, nil), http.StatusNoContent)
	}
	canceled := tagStorage(t, server, org.key, "project", "acme").UsedStorage

	kept := sizeOf(stored)
	if want := kept + 2*sizeOf(archive); uploading != want || canceled != kept {
		t.Fatalf("used storage = %d uploading then %d canceled, want %d then %d", uploading, canceled, want, kept)
	}
}

func TestModelsAreFilteredByTag(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a, b, c := registerModel(t, server, org.key, "a"), registerModel(t, server, org.key, "b"), registerModel(t, server, org.key, "c")
	setTag(t, server, org.key, a.ID, "project", "acme")
	setTag(t, server, org.key, a.ID, "site", "lyon")
	setTag(t, server, org.key, b.ID, "project", "beta")
	a.Tags = map[string]string{"project": "acme", "site": "lyon"}
	b.Tags = map[string]string{"project": "beta"}

	all := listModels(t, server, org.key)
	acme := modelsTagged(t, server, org.key, "project=acme")

	if want := []model.Model{a, b, c}; !reflect.DeepEqual(all, want) {
		t.Fatalf("models = %+v, want %+v", all, want)
	}
	if want := []model.Model{a}; !reflect.DeepEqual(acme, want) {
		t.Fatalf("models tagged project=acme = %+v, want %+v", acme, want)
	}
}

func TestAnotherOrganizationsModelOrTagIsNotFound(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t), newTenant(t)
	a := newModel(t, server, owner.key, "a")
	setTag(t, server, owner.key, a, "project", "acme")
	addTagDownloads(t, owner, model.Tag{Key: "project", Value: "downloaded"}, organization.MonthOf(time.Now()), 5)
	setTagLimits(t, server, owner.key, "project", "capped", map[string]int64{"download_limit": 5})
	missing := uuid.NewV7().String()
	value := map[string]string{"value": "beta"}
	tests := []struct {
		name    string
		key     string
		method  string
		url     string
		missing string
		body    any
	}{
		{"set on another organization's model", other.key, http.MethodPut, tagURL(server, a, "project"), tagURL(server, missing, "project"), value},
		{"remove from another organization's model", other.key, http.MethodDelete, tagURL(server, a, "project"), tagURL(server, missing, "project"), nil},
		{"storage of another organization's tag", other.key, http.MethodGet, tagStorageURL(server, "project", "acme"), tagStorageURL(server, "project", "never-used"), nil},
		{"downloads of another organization's tag", other.key, http.MethodGet, tagStorageURL(server, "project", "downloaded"), tagStorageURL(server, "project", "never-used"), nil},
		{"download limit of another organization's tag", other.key, http.MethodGet, tagStorageURL(server, "project", "capped"), tagStorageURL(server, "project", "never-used"), nil},
		{"set on a malformed model", owner.key, http.MethodPut, tagURL(server, "not-a-uuid", "project"), tagURL(server, missing, "project"), value},
		{"remove from a malformed model", owner.key, http.MethodDelete, tagURL(server, "not-a-uuid", "project"), tagURL(server, missing, "project"), nil},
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
	if got := tagStorage(t, server, owner.key, "project", "acme").Models; len(got) != 1 || got[0].ID != a {
		t.Fatalf("owner's acme models = %+v, want only %s", got, a)
	}
}

func TestInvalidTagRequestsAreRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a := newModel(t, server, org.key, "a")
	keyRule := "invalid tag: key must be 1 to 63 characters of a-z, 0-9, '.', '_' or '-', starting with a letter or digit"
	valueRule := "invalid tag: value must be 1 to 255 characters other than '.' or '..', with no control character, bidi control, zero-width space or surrounding space"
	type refusal struct {
		name   string
		method string
		url    string
		body   any
		reason string
	}
	setKey := func(name, key string) refusal {
		return refusal{name, http.MethodPut, tagURL(server, a, key), map[string]string{"value": "acme"}, keyRule}
	}
	setValue := func(name, value string) refusal {
		return refusal{name, http.MethodPut, tagURL(server, a, "project"), map[string]string{"value": value}, valueRule}
	}
	tests := []refusal{
		setKey("uppercase key", "Project"),
		setKey("dash-leading key", "-project"),
		setKey("64-character key", strings.Repeat("a", 64)),
		setValue("empty value", ""),
		setValue("leading space", " acme"),
		setValue("trailing space", "acme "),
		setValue("control character", "ac\tme"),
		setValue("format character", "acme\u200b"),
		setValue("256-character value", strings.Repeat("é", 256)),
		setValue("dot value", "."),
		setValue("dot-dot value", ".."),
		{"filter without an equals sign", http.MethodGet, server.URL + "/v1/models?tag=project", nil, "invalid request: tag must be key=value"},
		{"filter of only an equals sign", http.MethodGet, server.URL + "/v1/models?tag=%3D", nil, "invalid request: tag must be key=value"},
		{"filter breaking the key rule", http.MethodGet, server.URL + "/v1/models?tag=-project%3Dacme", nil, keyRule},
		{"filter breaking the value rule", http.MethodGet, server.URL + "/v1/models?tag=project%3D", nil, valueRule},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, tt.method, tt.url, org.key, tt.body)

			wantStatus(t, res, http.StatusBadRequest)
			if reason := decode[struct{ Error string }](t, res).Error; reason != tt.reason {
				t.Fatalf("reason = %q, want %q", reason, tt.reason)
			}
		})
	}
}

func TestTwentyFirstTagIsRefusedButReplacingAtTwentySucceeds(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a := registerModel(t, server, org.key, "a")
	a.Tags = map[string]string{}
	for i := range 20 {
		key := fmt.Sprintf("k%d", i)
		setTag(t, server, org.key, a.ID, key, "v")
		a.Tags[key] = "v"
	}

	refused := call(t, http.MethodPut, tagURL(server, a.ID, "k20"), org.key, map[string]string{"value": "v"})
	setTag(t, server, org.key, a.ID, "k0", "replaced")

	wantStatus(t, refused, http.StatusBadRequest)
	if reason := decode[struct{ Error string }](t, refused).Error; reason != "invalid tag: a model carries at most 20 tags" {
		t.Fatalf("reason = %q, want the 20-tag limit", reason)
	}
	a.Tags["k0"] = "replaced"
	if models := listModels(t, server, org.key); !reflect.DeepEqual(models, []model.Model{a}) {
		t.Fatalf("models = %+v, want [%+v]", models, a)
	}
}

func TestConcurrentNewKeysNeverPassTwentyTags(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a := newModel(t, server, org.key, "a")
	for i := range 19 {
		setTag(t, server, org.key, a, fmt.Sprintf("k%d", i), "v")
	}
	value := map[string]string{"value": "v"}
	requests := []*http.Request{request(t, http.MethodPut, tagURL(server, a, "new0"), org.key, value), request(t, http.MethodPut, tagURL(server, a, "new1"), org.key, value)}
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
	if want := []int{http.StatusNoContent, http.StatusBadRequest}; !slices.Equal(statuses, want) {
		t.Fatalf("statuses = %v, want %v", statuses, want)
	}
}

func TestAModelCreatedWithUpToTwentyFullSizeTagsIsListedUnderThem(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tags := map[string]string{}
	for i := range 20 {
		tags[fmt.Sprintf("%02d", i)+strings.Repeat("k", 61)] = strings.Repeat("😀", 255)
	}

	res := call(t, http.MethodPost, server.URL+"/v1/models", org.key, map[string]any{"name": "detector", "builds": everyBuild(), "tags": tags})

	wantStatus(t, res, http.StatusCreated)
	created := decode[model.Model](t, res)
	if !reflect.DeepEqual(created.Tags, tags) {
		t.Fatalf("got %d tags, want the 20 sent", len(created.Tags))
	}
	for key, value := range tags {
		if models := modelsTagged(t, server, org.key, key+"="+value); !reflect.DeepEqual(models, []model.Model{created}) {
			t.Fatalf("%d models listed under tag key %.2s…, want only model %s", len(models), key, created.ID)
		}
	}
}

func TestTagsBreakingARuleAtCreationCreateNoModel(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tooMany := map[string]string{}
	for i := range 21 {
		tooMany[fmt.Sprintf("k%d", i)] = "v"
	}
	withTags := func(tags any) map[string]any {
		return map[string]any{"name": "detector", "builds": everyBuild(), "tags": tags}
	}
	tests := []struct {
		name string
		body any
	}{
		{"21 tags", withTags(tooMany)},
		{"invalid key", withTags(map[string]string{"Project": "acme"})},
		{"invalid value", withTags(map[string]string{"project": " acme"})},
		{"null value", withTags(map[string]any{"project": nil})},
		{"key given twice", json.RawMessage(`{"name":"detector","builds":[{"runtime":"onnxruntime","quantizations":["fp32"]}],"tags":{"project":"acme","project":"beta"}}`)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPost, server.URL+"/v1/models", org.key, tt.body)

			wantStatus(t, res, http.StatusBadRequest)
			if models := listModels(t, server, org.key); len(models) != 0 {
				t.Fatalf("models = %+v, want none", models)
			}
		})
	}
}

func TestAModelCreationOverTheBodyCapIsRefusedAsTooLarge(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)

	res := call(t, http.MethodPost, server.URL+"/v1/models", org.key, map[string]any{"name": strings.Repeat(" ", 64<<10) + "detector", "builds": everyBuild()})

	wantStatus(t, res, http.StatusRequestEntityTooLarge)
	if models := listModels(t, server, org.key); len(models) != 0 {
		t.Fatalf("models = %+v, want none", models)
	}
}

func TestTagValueWithReservedCharactersRoundTrips(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	a := registerModel(t, server, org.key, "a")
	value := "team/a=b&c Lyon 東京"

	setTag(t, server, org.key, a.ID, "project", value)

	a.Tags = map[string]string{"project": value}
	if models := modelsTagged(t, server, org.key, "project="+value); !reflect.DeepEqual(models, []model.Model{a}) {
		t.Fatalf("models tagged = %+v, want [%+v]", models, a)
	}
	want := model.TagStorage{Key: "project", Value: value, StorageLimit: -1, RemainingStorage: -1, DownloadLimit: -1, Models: []model.ModelUsage{{ID: a.ID, Name: "a"}}, Months: thisMonth(0)}
	if got := tagStorage(t, server, org.key, "project", value); !reflect.DeepEqual(got, want) {
		t.Fatalf("tag storage = %+v, want %+v", got, want)
	}
}
