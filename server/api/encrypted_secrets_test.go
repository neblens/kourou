package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/subscription"
	"github.com/neblens/kourou/server/common/driver/keys/transit/transittest"
)

func withMasterKey(t *testing.T) Config {
	t.Helper()
	cfg := testConfig
	cfg.Keys, _ = transittest.NewKeys(t)
	return cfg
}

func withDeletedMasterKey(t *testing.T) Config {
	t.Helper()
	cfg := testConfig
	keys, transitCfg := transittest.NewKeys(t)
	if err := transittest.Delete(transitCfg); err != nil {
		t.Fatal(err)
	}
	cfg.Keys = keys
	return cfg
}

func stored(t *testing.T, org tenant, id string) subscription.Subscription {
	t.Helper()
	s, err := testConfig.Subscriptions.Get(context.Background(), org.id, id)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func wantWrapped(t *testing.T, s subscription.Subscription, secret string) {
	t.Helper()
	if s.Secret != "" || s.WrappedSecret == "" || strings.Contains(s.WrappedSecret, secret) {
		t.Fatalf("stored secret = %q, wrapped = %q, want only a wrapped secret not holding %q", s.Secret, s.WrappedSecret, secret)
	}
}

func uploadAndDrain(t *testing.T, cfg Config, org tenant) {
	t.Helper()
	server := newServerWith(t, cfg)
	newTarget(t, server, org).upload(t, server, org.key, newArchive())
	drainWith(t, cfg.Jobs, jobHandlers(cfg, testWebhooks, time.Now))
}

func TestWithAMasterKeyASecretIsStoredOnlyWrappedAndSignsWithTheSecretReturnedAtCreation(t *testing.T) {
	cfg, org := withMasterKey(t), newTenant(t)
	rc := newReceiver(t)
	s := subscribe(t, newServerWith(t, cfg), org.key, rc.server.URL)

	uploadAndDrain(t, cfg, org)

	wantWrapped(t, stored(t, org, s.ID), s.Secret)
	onlyEvent(t, rc, s.Secret)
}

func TestPlaintextSecretsAreWrappedAtStartEvenByTwoReplicasAndStillSign(t *testing.T) {
	cfg, org := withMasterKey(t), newTenant(t)
	rc := newReceiver(t)
	s := subscribe(t, newServer(t), org.key, rc.server.URL)

	var replicas sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		replicas.Go(func() { errs[i] = subscription.EncryptSecrets(context.Background(), cfg.Subscriptions, cfg.Keys) })
	}
	replicas.Wait()
	uploadAndDrain(t, cfg, org)

	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("encrypt secrets = %v and %v, want both to succeed", errs[0], errs[1])
	}
	wantWrapped(t, stored(t, org, s.ID), s.Secret)
	onlyEvent(t, rc, s.Secret)
}

func TestAPIStartFailsNamingTheReasonWhenAPlaintextSecretCannotBeWrapped(t *testing.T) {
	org := newTenant(t)
	subscribe(t, newServer(t), org.key, "https://hooks.example/kourou")
	cfg := withDeletedMasterKey(t)
	cfg.Addr = "127.0.0.1:0"
	api, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	err = api.Run(ctx)

	if err == nil || !strings.HasPrefix(err.Error(), "master key: encrypt subscription secrets: ") {
		t.Fatalf("Run = %v, want master key: encrypt subscription secrets: ...", err)
	}
}

func TestAWrappedSecretOnAServerWithoutAMasterKeyIsNeverPosted(t *testing.T) {
	org := newTenant(t)
	rc := newReceiver(t)
	s := subscribe(t, newServerWith(t, withMasterKey(t)), org.key, rc.server.URL)

	err := deliverAttempt(t, org, s.ID, 1, testWebhooks)

	if err == nil {
		t.Fatal("delivery = nil, want an error")
	}
	wantNoDelivery(t, rc)
}

func TestWithAMasterKeyThatFailsASubscriptionIsRefusedAndNotStored(t *testing.T) {
	server, org := newServerWith(t, withDeletedMasterKey(t)), newTenant(t)

	res := call(t, http.MethodPost, subscriptionsURL(server), org.key, map[string]string{"url": "https://hooks.example/kourou"})

	wantStatus(t, res, http.StatusInternalServerError)
	if got := listSubscriptions(t, server, org.key); len(got) != 0 {
		t.Fatalf("subscriptions = %+v, want none", got)
	}
}
