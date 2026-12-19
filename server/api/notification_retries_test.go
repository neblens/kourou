package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/subscription"
)

func notificationsURL(server *httptest.Server) string {
	return server.URL + "/v1/notifications"
}

func readRetries(t *testing.T, server *httptest.Server, key string) subscription.Settings {
	t.Helper()
	res := call(t, http.MethodGet, notificationsURL(server), key, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[subscription.Settings](t, res)
}

func setRetries(t *testing.T, server *httptest.Server, key string, retries int) {
	t.Helper()
	res := call(t, http.MethodPatch, notificationsURL(server), key, map[string]int{"retries": retries})
	wantStatus(t, res, http.StatusOK)
	if got := decode[subscription.Settings](t, res); got.Retries != retries {
		t.Fatalf("set retries = %+v, want %d", got, retries)
	}
}

func TestNotificationRetriesOutsideElevenToSixteenAreRefusedNamingTheRange(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tests := []struct {
		name string
		body any
	}{
		{"under 11", map[string]int{"retries": 10}},
		{"over 16", map[string]int{"retries": 17}},
		{"missing", map[string]any{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPatch, notificationsURL(server), org.key, tt.body)

			wantStatus(t, res, http.StatusBadRequest)
			if got, want := decode[map[string]string](t, res), map[string]string{"error": "invalid retries: must be 11 to 16"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("body = %v, want %v", got, want)
			}
		})
	}
	if got := readRetries(t, server, org.key); got.Retries != 14 {
		t.Fatalf("retries = %d, want 14 kept", got.Retries)
	}
}

func TestSettingNotificationRetriesInOneOrganizationLeavesAnotherAtItsOwn(t *testing.T) {
	server := newServer(t)
	first, second := newTenant(t), newTenant(t)
	setRetries(t, server, second.key, 11)

	setRetries(t, server, first.key, 16)

	if got := [2]int{readRetries(t, server, first.key).Retries, readRetries(t, server, second.key).Retries}; got != [2]int{16, 11} {
		t.Fatalf("retries = %v, want [16 11]", got)
	}
}

func queuedRetries(t *testing.T, org tenant) []int {
	t.Helper()
	var retries []int
	record := func(_ context.Context, j job.Job) error {
		var n subscription.Notification
		if err := json.Unmarshal(j.Payload, &n); err != nil {
			t.Fatal(err)
		}
		if j.OrganizationID == org.id {
			retries = append(retries, n.Retries)
		}
		return nil
	}
	drainWith(t, testConfig.Jobs, map[string]job.Handler{subscription.KindNotifyUpload: record})
	slices.Sort(retries)
	return retries
}

func TestQueuedNotificationKeepsTheRetriesOfItsCreationAndTheNextGetsTheNewCount(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	subscribeUntilDone(t, server, org.key, "https://hooks.example/kourou")
	before, after := registerModel(t, server, org.key, uniqueName()), registerModel(t, server, org.key, uniqueName())
	wantStatus(t, call(t, http.MethodDelete, modelURL(server, before.ID), org.key, nil), http.StatusNoContent)

	setRetries(t, server, org.key, 16)
	wantStatus(t, call(t, http.MethodDelete, modelURL(server, after.ID), org.key, nil), http.StatusNoContent)

	if got := queuedRetries(t, org); !reflect.DeepEqual(got, []int{14, 16}) {
		t.Fatalf("queued notifications' retries = %v, want [14 16]", got)
	}
}
