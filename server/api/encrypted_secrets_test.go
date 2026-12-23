package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
)

func TestASecretIsStoredOnlyWrappedAndSignsWithTheSecretReturnedAtCreation(t *testing.T) {
	server, org := newServer(t), newTenant(t)
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)

	newTarget(t, server, org).upload(t, server, org.key, newArchive())
	drainWith(t, testConfig.Jobs, jobHandlers(testConfig, testWebhooks, time.Now))

	stored, err := testConfig.Subscriptions.Get(context.Background(), org.id, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Secret != "" || stored.WrappedSecret == "" || strings.Contains(stored.WrappedSecret, s.Secret) {
		t.Fatalf("stored secret = %q, wrapped = %q, want only a wrapped secret not holding %q", stored.Secret, stored.WrappedSecret, s.Secret)
	}
	onlyEvent(t, rc, s.Secret)
}

func TestANotificationWhoseSecretTheMasterKeyCannotReadIsNeverPosted(t *testing.T) {
	org := newTenant(t)
	rc := newReceiver(t)
	cfg := testConfig
	cfg.Keys, _ = transittest.NewKeys(t)
	s := subscribe(t, newServerWith(t, cfg), org.key, rc.server.URL)

	err := deliverAttempt(t, org, s.ID, 1, testWebhooks)

	if err == nil {
		t.Fatal("delivery = nil, want an error")
	}
	wantNoDelivery(t, rc)
}

func TestWhenTheMasterKeyFailsASubscriptionIsRefusedAndNotStored(t *testing.T) {
	keys, transitCfg := transittest.NewKeys(t)
	if err := transittest.Delete(transitCfg); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig
	cfg.Keys = keys
	server, org := newServerWith(t, cfg), newTenant(t)

	res := call(t, http.MethodPost, subscriptionsURL(server), org.key, map[string]string{"url": "https://hooks.example/kourou"})

	wantStatus(t, res, http.StatusInternalServerError)
	if got := listSubscriptions(t, server, org.key); len(got) != 0 {
		t.Fatalf("subscriptions = %+v, want none", got)
	}
}
