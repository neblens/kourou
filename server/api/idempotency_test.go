package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/organization"
)

type attempt struct {
	url  string
	body any
}

func keyedRequest(t *testing.T, a attempt, apiKey, idempotencyKey string) *http.Request {
	t.Helper()
	req := request(t, http.MethodPost, a.url, apiKey, a.body)
	req.Header.Set("Idempotency-Key", idempotencyKey)
	return req
}

func callWithKey(t *testing.T, a attempt, apiKey, idempotencyKey string) response {
	t.Helper()
	return send(t, keyedRequest(t, a, apiKey, idempotencyKey))
}

func asObject(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var object map[string]any
	if err := json.Unmarshal(body, &object); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	delete(object, "url")
	delete(object, "expires_at")
	return object
}

func idOf(t *testing.T, res response) string {
	t.Helper()
	return decode[struct{ ID string }](t, res).ID
}

func modelAttempt(server *httptest.Server, name string, tags map[string]string) attempt {
	return attempt{server.URL + "/v1/models", map[string]any{"name": name, "builds": everyBuild(), "tags": tags}}
}

func versionAttempt(server *httptest.Server, modelID, name string) attempt {
	return attempt{versionsURL(server, modelID), map[string]string{"name": name}}
}

func buildAttempt(tg target, quantization string, archive []byte) attempt {
	return attempt{tg.collection, buildPair("onnxruntime", quantization, archive)}
}

func TestACreationRepeatedWithItsKeyReturnsTheObjectAlreadyCreatedAndOnlyOneExists(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name  string
		setup func(t *testing.T, org tenant) (first, again attempt, count func() int)
	}{
		{"model with tags", func(t *testing.T, org tenant) (attempt, attempt, func() int) {
			a := modelAttempt(server, "detector", map[string]string{"project": "acme"})
			return a, a, func() int { return len(listModels(t, server, org.key)) }
		}},
		{"version", func(t *testing.T, org tenant) (attempt, attempt, func() int) {
			modelID := newModel(t, server, org.key, "detector")
			a := versionAttempt(server, modelID, "v1")
			return a, a, func() int { return len(listVersions(t, server, org.key, modelID)) }
		}},
		{"build start without a quantization then with fp32", func(t *testing.T, org tenant) (attempt, attempt, func() int) {
			tg, archive := newTarget(t, server, org), newArchive()
			return buildAttempt(tg, "", archive), buildAttempt(tg, model.DefaultQuantization, archive), func() int { return len(unfinishedUploadsUnder(t, tg.prefix)) }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			first, again, count := tt.setup(t, org)

			created := callWithKey(t, first, org.key, "retry 1")
			replayed := callWithKey(t, again, org.key, "retry 1")

			wantStatus(t, created, http.StatusCreated)
			wantStatus(t, replayed, http.StatusCreated)
			if got, want := asObject(t, replayed.body), asObject(t, created.body); !reflect.DeepEqual(got, want) {
				t.Fatalf("replay = %v, want %v", got, want)
			}
			if n := count(); n != 1 {
				t.Fatalf("objects = %d, want 1", n)
			}
		})
	}
}

func TestAReplayReturnsTheObjectAsItIsNow(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name  string
		setup func(t *testing.T, org tenant) (a attempt, change func(created response) []byte)
	}{
		{"tags edited", func(t *testing.T, org tenant) (attempt, func(response) []byte) {
			return modelAttempt(server, "detector", map[string]string{"project": "acme"}), func(created response) []byte {
				id := idOf(t, created)
				setTag(t, server, org.key, id, "project", "beta")
				setTag(t, server, org.key, id, "site", "lyon")
				now, err := json.Marshal(decode[model.ModelDetail](t, call(t, http.MethodGet, modelURL(server, id), org.key, nil)).Model)
				if err != nil {
					t.Fatal(err)
				}
				return now
			}
		}},
		{"version protected", func(t *testing.T, org tenant) (attempt, func(response) []byte) {
			modelID := newModel(t, server, org.key, "detector")
			return versionAttempt(server, modelID, "v1"), func(created response) []byte {
				protected, err := json.Marshal(protect(t, server, org.key, decode[model.Version](t, created), modelID, true))
				if err != nil {
					t.Fatal(err)
				}
				return protected
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			a, change := tt.setup(t, org)
			created := callWithKey(t, a, org.key, "retry-1")
			wantStatus(t, created, http.StatusCreated)
			now := change(created)

			replayed := callWithKey(t, a, org.key, "retry-1")

			wantStatus(t, replayed, http.StatusCreated)
			if got, want := asObject(t, replayed.body), asObject(t, now); !reflect.DeepEqual(got, want) {
				t.Fatalf("replay = %v, want the object as it is now %v", got, want)
			}
		})
	}
}

func TestAKeyReusedWithADifferentRequestIsRefusedAndCreatesNothing(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name  string
		setup func(t *testing.T, org tenant) (first, second attempt, secondObjects func() int)
	}{
		{"another name", func(t *testing.T, org tenant) (attempt, attempt, func() int) {
			return modelAttempt(server, "detector", nil), modelAttempt(server, "classifier", nil), func() int {
				return len(slices.DeleteFunc(listModels(t, server, org.key), func(m model.Model) bool { return m.Name != "classifier" }))
			}
		}},
		{"another parent", func(t *testing.T, org tenant) (attempt, attempt, func() int) {
			first, other := newModel(t, server, org.key, "detector"), newModel(t, server, org.key, "classifier")
			return versionAttempt(server, first, "v1"), versionAttempt(server, other, "v1"), func() int { return len(listVersions(t, server, org.key, other)) }
		}},
		{"another creation kind", func(t *testing.T, org tenant) (attempt, attempt, func() int) {
			modelID := newModel(t, server, org.key, "detector")
			return modelAttempt(server, "classifier", nil), versionAttempt(server, modelID, "v1"), func() int { return len(listVersions(t, server, org.key, modelID)) }
		}},
		{"another upload lifetime", func(t *testing.T, org tenant) (attempt, attempt, func() int) {
			tg, archive := newTarget(t, server, org), newArchive()
			longer := buildPair("onnxruntime", "fp32", archive)
			longer["upload_lifetime"] = 2 * model.DefaultUploadLifetime
			return buildAttempt(tg, "fp32", archive), attempt{tg.collection, longer}, func() int { return len(unfinishedUploadsUnder(t, tg.prefix)) - 1 }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			first, second, secondObjects := tt.setup(t, org)
			wantStatus(t, callWithKey(t, first, org.key, "retry-1"), http.StatusCreated)

			res := callWithKey(t, second, org.key, "retry-1")

			wantRefusal(t, res, http.StatusUnprocessableEntity, model.ErrIdempotencyKeyReused.Error())
			if n := secondObjects(); n != 0 {
				t.Fatalf("second request created %d objects, want none", n)
			}
		})
	}
}

func TestABuildStartRepeatedWithItsKeyReturnsTheUploadInProgressWithItsReceivedBytes(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	archive := bigArchive(t, 6*mib)
	a := buildAttempt(tg, "fp32", archive)
	first := decode[uploadStatus](t, callWithKey(t, a, org.key, "retry-1"))
	wantStatus(t, chunk(t, server, first.URL, 0, len(archive), archive[:5*mib]), http.StatusNoContent)

	res := callWithKey(t, a, org.key, "retry-1")

	wantStatus(t, res, http.StatusCreated)
	replayed := decode[uploadStatus](t, res)
	want := uploadStatus{ID: first.ID, State: model.StateUploading, UploadExpiresAt: first.UploadExpiresAt, Size: int64(len(archive)), Received: 5 * mib, URL: replayed.URL, ExpiresAt: replayed.ExpiresAt}
	if !reflect.DeepEqual(replayed, want) {
		t.Fatalf("replay = %+v, want %+v", replayed, want)
	}
	wantStatus(t, chunk(t, server, replayed.URL, 5*mib, len(archive), archive[5*mib:]), http.StatusCreated)
	if stored := storedFile(t, org, tg, first.ID); !reflect.DeepEqual(stored, archive) {
		t.Fatalf("stored %d bytes, want the %d bytes sent", len(stored), len(archive))
	}
}

func TestABuildReplayIsNotRefusedByWhatChangedSinceTheFirstAttempt(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name   string
		change func(t *testing.T, org tenant, tg target)
	}{
		{"storage limit reached", func(t *testing.T, org tenant, _ target) {
			patchOrganization(t, org, organization.Patch{StorageLimit: new(int64(1))})
		}},
		{"file size cap lowered", func(t *testing.T, org tenant, _ target) {
			patchOrganization(t, org, organization.Patch{SetsMaxFileSize: true, MaxFileSize: new(int64(1))})
		}},
		{"declared build deleted", func(t *testing.T, org tenant, tg target) {
			wantStatus(t, call(t, http.MethodDelete, modelBuildURL(server, tg.modelID, "onnxruntime", "fp32"), org.key, nil), http.StatusOK)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			tg := newTarget(t, server, org)
			a := buildAttempt(tg, "fp32", newArchive())
			first := callWithKey(t, a, org.key, "retry-1")
			wantStatus(t, first, http.StatusCreated)
			tt.change(t, org, tg)

			res := callWithKey(t, a, org.key, "retry-1")

			wantStatus(t, res, http.StatusCreated)
			if got, want := idOf(t, res), idOf(t, first); got != want {
				t.Fatalf("replayed build = %s, want %s", got, want)
			}
		})
	}
}

func TestAReplayOfACanceledOrExpiredUploadIsGoneAndANewKeyStartsANewUpload(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name string
		end  func(t *testing.T, org tenant, tg target, buildID string)
	}{
		{"canceled", func(t *testing.T, org tenant, tg target, buildID string) {
			wantStatus(t, call(t, http.MethodDelete, tg.uploadURL(buildID), org.key, nil), http.StatusNoContent)
		}},
		{"expired", func(t *testing.T, _ tenant, _ target, buildID string) {
			seedRows(t, "UPDATE api.builds SET upload_expires_at = now() - interval '1 minute' WHERE id = $1", buildID)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			tg := newTarget(t, server, org)
			a := buildAttempt(tg, "fp32", newArchive())
			first := callWithKey(t, a, org.key, "retry-1")
			wantStatus(t, first, http.StatusCreated)
			tt.end(t, org, tg, idOf(t, first))

			replayed := callWithKey(t, a, org.key, "retry-1")
			fresh := callWithKey(t, a, org.key, "retry-2")

			wantCanceled(t, replayed)
			wantStatus(t, fresh, http.StatusCreated)
			if idOf(t, fresh) == idOf(t, first) {
				t.Fatalf("new key answered build %s again, want a new upload", idOf(t, first))
			}
		})
	}
}

func TestTwoSimultaneousCreationsWithOneKeyCreateOneObjectAndBothReturnIt(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name  string
		setup func(t *testing.T, org tenant) (attempt, func() int)
	}{
		{"version", func(t *testing.T, org tenant) (attempt, func() int) {
			modelID := newModel(t, server, org.key, "detector")
			return versionAttempt(server, modelID, "v1"), func() int { return len(listVersions(t, server, org.key, modelID)) }
		}},
		{"build start", func(t *testing.T, org tenant) (attempt, func() int) {
			tg := newTarget(t, server, org)
			return buildAttempt(tg, "fp32", newArchive()), func() int { return len(unfinishedUploadsUnder(t, tg.prefix)) }
		}},
		{"build start with room for only one", func(t *testing.T, org tenant) (attempt, func() int) {
			tg := newTarget(t, server, org)
			archive := newArchive()
			patchOrganization(t, org, organization.Patch{StorageLimit: new(sizeOf(archive))})
			return buildAttempt(tg, "fp32", archive), func() int { return len(unfinishedUploadsUnder(t, tg.prefix)) }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			a, count := tt.setup(t, org)
			requests := []*http.Request{keyedRequest(t, a, org.key, "retry-1"), keyedRequest(t, a, org.key, "retry-1"), keyedRequest(t, a, org.key, "retry-1")}
			statuses, ids, errs := make([]int, len(requests)), make([]string, len(requests)), make([]error, len(requests))

			var wg sync.WaitGroup
			for i, req := range requests {
				wg.Go(func() {
					res, err := http.DefaultClient.Do(req)
					if err != nil {
						errs[i] = err
						return
					}
					defer func() { _ = res.Body.Close() }()
					body, err := io.ReadAll(res.Body)
					var created struct{ ID string }
					statuses[i], errs[i] = res.StatusCode, errors.Join(err, json.Unmarshal(body, &created))
					ids[i] = created.ID
				})
			}
			wg.Wait()

			if err := errors.Join(errs...); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(statuses, []int{http.StatusCreated, http.StatusCreated, http.StatusCreated}) || ids[0] == "" || len(slices.Compact(slices.Clone(ids))) != 1 {
				t.Fatalf("statuses = %v with ids %v, want 201 with one id each time", statuses, ids)
			}
			if n := count(); n != 1 {
				t.Fatalf("objects = %d, want 1", n)
			}
		})
	}
}

func TestAKeyBelongsToItsOrganization(t *testing.T) {
	server := newServer(t)
	org, other := newTenant(t), newTenant(t)
	_, colleague := newKey(t, org.id, "colleague")
	a := modelAttempt(server, "detector", nil)
	first := callWithKey(t, a, org.key, "retry-1")
	wantStatus(t, first, http.StatusCreated)

	fromColleague := callWithKey(t, a, colleague, "retry-1")
	fromOther := callWithKey(t, a, other.key, "retry-1")

	wantStatus(t, fromColleague, http.StatusCreated)
	wantStatus(t, fromOther, http.StatusCreated)
	if idOf(t, fromColleague) != idOf(t, first) || idOf(t, fromOther) == idOf(t, first) {
		t.Fatalf("colleague got %s and another organization %s, want %s then another model", idOf(t, fromColleague), idOf(t, fromOther), idOf(t, first))
	}
}

func TestAKeyIsForgottenWithTheObjectItCreated(t *testing.T) {
	server := newServer(t)
	tests := []struct {
		name  string
		setup func(t *testing.T, org tenant) (a attempt, url func(id string) string)
	}{
		{"model", func(*testing.T, tenant) (attempt, func(string) string) {
			return modelAttempt(server, "detector", nil), func(id string) string { return modelURL(server, id) }
		}},
		{"version", func(t *testing.T, org tenant) (attempt, func(string) string) {
			modelID := newModel(t, server, org.key, "detector")
			return versionAttempt(server, modelID, "v1"), func(id string) string { return versionURL(server, modelID, id) }
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			a, url := tt.setup(t, org)
			first := callWithKey(t, a, org.key, "retry-1")
			wantStatus(t, first, http.StatusCreated)
			wantStatus(t, call(t, http.MethodDelete, url(idOf(t, first)), org.key, nil), http.StatusNoContent)

			again := callWithKey(t, a, org.key, "retry-1")

			wantStatus(t, again, http.StatusCreated)
			if idOf(t, again) == idOf(t, first) {
				t.Fatalf("replay answered the deleted %s, want a new one", idOf(t, first))
			}
		})
	}
}

func TestAKeyWhoseFirstAttemptFailedIsFreeForTheNextCall(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	modelID := newModel(t, server, org.key, "detector")
	createVersion(t, server, org.key, modelID, "v1")
	wantStatus(t, callWithKey(t, versionAttempt(server, modelID, "v1"), org.key, "retry-1"), http.StatusConflict)

	res := callWithKey(t, versionAttempt(server, modelID, "v2"), org.key, "retry-1")

	wantStatus(t, res, http.StatusCreated)
}

func TestAMalformedKeyIsRefusedAndCreatesNothing(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)

	res := callWithKey(t, modelAttempt(server, "detector", nil), org.key, strings.Repeat("k", 256))

	wantRefusal(t, res, http.StatusBadRequest, model.ErrInvalidIdempotencyKey.Error())
	if models := listModels(t, server, org.key); len(models) != 0 {
		t.Fatalf("models = %+v, want none", models)
	}
}
