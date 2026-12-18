package api

import (
	"bytes"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"uuid"

	"github.com/neblens/kourou/core/domain/subscription"
)

func subscriptionsURL(server *httptest.Server) string {
	return server.URL + "/v1/subscriptions"
}

func subscribe(t *testing.T, server *httptest.Server, key, url string) subscription.Subscription {
	t.Helper()
	res := call(t, http.MethodPost, subscriptionsURL(server), key, map[string]string{"url": url})
	wantStatus(t, res, http.StatusCreated)
	return decode[subscription.Subscription](t, res)
}

func listSubscriptions(t *testing.T, server *httptest.Server, key string) []subscription.Subscription {
	t.Helper()
	res := call(t, http.MethodGet, subscriptionsURL(server), key, nil)
	wantStatus(t, res, http.StatusOK)
	return decode[[]subscription.Subscription](t, res)
}

func unsubscribe(t *testing.T, server *httptest.Server, key, id string) {
	t.Helper()
	wantStatus(t, call(t, http.MethodDelete, subscriptionsURL(server)+"/"+id, key, nil), http.StatusNoContent)
}

func withoutSecret(s subscription.Subscription) subscription.Subscription {
	s.Secret = ""
	return s
}

func TestSubscriptionSecretIsShownOnlyAtCreation(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)

	created := subscribe(t, server, org.key, "https://hooks.example/kourou")
	listed := listSubscriptions(t, server, org.key)

	if secret, err := hex.DecodeString(created.Secret); err != nil || len(secret) != 32 || created.URL != "https://hooks.example/kourou" {
		t.Fatalf("created = %+v, want the URL and a secret of 32 hex-encoded bytes", created)
	}
	if want := []subscription.Subscription{withoutSecret(created)}; !reflect.DeepEqual(listed, want) {
		t.Fatalf("list = %+v, want %+v without the secret", listed, want)
	}
}

func TestDeletedSubscriptionLeavesTheList(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	kept := subscribe(t, server, org.key, "https://hooks.example/kept")
	deleted := subscribe(t, server, org.key, "https://hooks.example/deleted")

	unsubscribe(t, server, org.key, deleted.ID)

	if listed, want := listSubscriptions(t, server, org.key), []subscription.Subscription{withoutSecret(kept)}; !reflect.DeepEqual(listed, want) {
		t.Fatalf("list = %+v, want %+v", listed, want)
	}
}

func TestDeletingAnotherOrganizationsSubscriptionAnswersLikeAMissingOne(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t), newTenant(t)
	foreign := subscribe(t, server, owner.key, "https://hooks.example/owner")
	missing := call(t, http.MethodDelete, subscriptionsURL(server)+"/"+uuid.NewV7().String(), other.key, nil)

	got := call(t, http.MethodDelete, subscriptionsURL(server)+"/"+foreign.ID, other.key, nil)

	if got.status != http.StatusNotFound || got.status != missing.status || !bytes.Equal(got.body, missing.body) {
		t.Fatalf("answer = %d %s, want 404 like the missing one's %d %s", got.status, got.body, missing.status, missing.body)
	}
	if listed := listSubscriptions(t, server, owner.key); !reflect.DeepEqual(listed, []subscription.Subscription{withoutSecret(foreign)}) {
		t.Fatalf("owner's list = %+v, want %+v kept", listed, foreign)
	}
}

func TestSubscriptionURLThatIsNotAPlainWebAddressIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tests := []struct {
		name string
		url  string
	}{
		{"not http", "ftp://hooks.example/kourou"},
		{"with credentials", "https://user:pass@hooks.example/kourou"},
		{"relative", "/kourou"},
		{"over 2048 characters", "https://hooks.example/" + strings.Repeat("a", 2049-len("https://hooks.example/"))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := call(t, http.MethodPost, subscriptionsURL(server), org.key, map[string]string{"url": tt.url})

			wantStatus(t, res, http.StatusBadRequest)
		})
	}
	if listed := listSubscriptions(t, server, org.key); len(listed) != 0 {
		t.Fatalf("list = %+v, want none created", listed)
	}
}

func TestPlainHTTPSubscriptionIsRefusedOnAnInstallOpeningNoRangeToIt(t *testing.T) {
	cfg := testConfig
	cfg.WebhookHTTPCIDRs = ""
	server := newServerWith(t, cfg)
	org := newTenant(t)

	res := call(t, http.MethodPost, subscriptionsURL(server), org.key, map[string]string{"url": "http://hooks.example/kourou"})

	wantStatus(t, res, http.StatusBadRequest)
}

func TestEleventhSubscriptionIsRefused(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	for range 10 {
		subscribe(t, server, org.key, "https://hooks.example/"+uniqueName())
	}

	res := call(t, http.MethodPost, subscriptionsURL(server), org.key, map[string]string{"url": "https://hooks.example/eleventh"})

	wantStatus(t, res, http.StatusBadRequest)
	if listed := listSubscriptions(t, server, org.key); len(listed) != 10 {
		t.Fatalf("subscriptions = %d, want 10", len(listed))
	}
}
