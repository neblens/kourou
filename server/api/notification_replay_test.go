package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/subscription"
)

func replayURL(server *httptest.Server, subscriptionID string) string {
	return subscriptionsURL(server) + "/" + subscriptionID + "/replay"
}

func replay(t *testing.T, server *httptest.Server, key, subscriptionID string, since time.Time) subscription.Replayed {
	t.Helper()
	res := call(t, http.MethodPost, replayURL(server, subscriptionID), key, map[string]time.Time{"since": since})
	wantStatus(t, res, http.StatusOK)
	return decode[subscription.Replayed](t, res)
}

func fillQueue(t *testing.T, org tenant, subscriptionID string, n int) {
	t.Helper()
	seedRows(t, "INSERT INTO api.jobs (id, organization_id, kind, payload) SELECT uuidv7(), $1::uuid, 'notify-upload', jsonb_build_object('subscription_id', $2::text) FROM generate_series(1, $3::int)", org.id, subscriptionID, n)
}

func emptyQueue(t *testing.T, subscriptionID string) {
	t.Helper()
	seedRows(t, "DELETE FROM api.jobs WHERE subscription_id = $1::uuid AND payload->'event' IS NULL", subscriptionID)
}

type giveUpAtOnce struct {
	job.Queue
}

func (q giveUpAtOnce) Retry(ctx context.Context, id string, _ time.Duration, _ string) error {
	return q.Done(ctx, id)
}

func TestGivenUpNotificationReplayedFromTheDayBeforeArrivesWithTheSameIDAndAFreshSignature(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	rc := newReceiver(t, http.StatusServiceUnavailable)
	s := subscribe(t, server, org.key, rc.server.URL)
	newTarget(t, server, org).upload(t, server, org.key, newArchive())
	drainWith(t, giveUpAtOnce{Queue: testConfig.Jobs}, jobHandlers(testConfig, testWebhooks, time.Now))

	got := replay(t, server, org.key, s.ID, time.Now().Add(-24*time.Hour))
	drain(t)

	deliveries := rc.deliveries()
	if got != (subscription.Replayed{Queued: 1}) || len(deliveries) != 2 {
		t.Fatalf("replay = %+v, deliveries = %d, want 1 queued and the given-up one delivered again", got, len(deliveries))
	}
	failed, replayed := signed(t, deliveries[0], s.Secret), signed(t, deliveries[1], s.Secret)
	if failed.Storage.ComputedAt = replayed.Storage.ComputedAt; !reflect.DeepEqual(failed, replayed) {
		t.Fatalf("events = %+v then %+v, want the same event replayed with its storage computed again", failed, replayed)
	}
}

func TestNotificationSkippedAtTheCapIsDeliveredByAReplayOnceTheQueueDrains(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)
	fillQueue(t, org, s.ID, 100)
	since := time.Now().Add(-time.Minute)
	b := decode[model.Build](t, newTarget(t, server, org).upload(t, server, org.key, newArchive()))
	emptyQueue(t, s.ID)

	got := replay(t, server, org.key, s.ID, since)
	drain(t)

	if event := onlyEvent(t, rc, s.Secret); got != (subscription.Replayed{Queued: 1}) || event.Type != subscription.TypeBuildStored || event.Build.ID != b.ID {
		t.Fatalf("replay = %+v, event = %+v, want 1 queued and build %s stored", got, event, b.ID)
	}
}

func TestSubscriptionCreatedAfterTheEventsReplaysTheLastWeeks(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	old := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))
	recent := decode[model.Build](t, tg.upload(t, server, org.key, newArchive()))
	seedRows(t, `UPDATE api.notifications SET created_at = created_at - interval '8 days', event = jsonb_set(event, '{created_at}', to_jsonb(created_at - interval '8 days'))
		WHERE organization_id = $1::uuid AND event->'build'->>'id' = $2`, org.id, old.ID)
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)

	got := replay(t, server, org.key, s.ID, time.Now().Add(-7*24*time.Hour))
	drain(t)

	if event := onlyEvent(t, rc, s.Secret); got != (subscription.Replayed{Queued: 1}) || event.Build.ID != recent.ID {
		t.Fatalf("replay = %+v, event = %+v, want 1 queued and build %s, not the 8-day-old %s", got, event, recent.ID, old.ID)
	}
}

func TestReplayLargerThanTheRoomThenAgainFromItsResumePointDeliversTheRest(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	var want []string
	for range 3 {
		want = append(want, decode[model.Build](t, tg.upload(t, server, org.key, newArchive())).ID)
	}
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)
	fillQueue(t, org, s.ID, 98)

	first := replay(t, server, org.key, s.ID, time.Now().Add(-time.Hour))
	emptyQueue(t, s.ID)
	drain(t)
	second := replay(t, server, org.key, s.ID, first.ResumeFrom)
	drain(t)

	var got []string
	for _, d := range rc.deliveries() {
		got = append(got, signed(t, d, s.Secret).Build.ID)
	}
	if first.Queued != 2 || first.ResumeFrom.IsZero() || second != (subscription.Replayed{Queued: 1}) || !reflect.DeepEqual(got, want) {
		t.Fatalf("replays = %+v then %+v, delivered %v, want 2 queued with a resume point, then 1, delivering %v in order", first, second, got, want)
	}
}

func TestDeletedModelsNotificationReplaysWithTheStorageOfTheTagsItNamed(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	m := registerModel(t, server, org.key, uniqueName())
	buildTarget(server, org, m.ID, createVersion(t, server, org.key, m.ID, "v1").ID).upload(t, server, org.key, newArchive())
	setTag(t, server, org.key, m.ID, "project", "acme")
	setTagLimit(t, server, org.key, "project", "acme", 1<<30)
	sibling := newTarget(t, server, org)
	setTag(t, server, org.key, sibling.modelID, "project", "acme")
	sibling.upload(t, server, org.key, newArchive())
	since := time.Now()
	wantStatus(t, call(t, http.MethodDelete, modelURL(server, m.ID), org.key, nil), http.StatusNoContent)
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)

	replay(t, server, org.key, s.ID, since)
	drain(t)

	project := tagStorage(t, server, org.key, "project", "acme")
	wantEvent(t, onlyEvent(t, rc, s.Secret), subscription.Event{
		Type:  "model.deleted",
		Model: named(m.ID, m.Name),
		Storage: subscription.Storage{
			Versions: []subscription.VersionUsage{},
			Tags:     []model.TagTotal{{Key: "project", Value: "acme", UsedStorage: project.UsedStorage, StorageLimit: project.StorageLimit}},
		},
	})
}

func TestReplayFromTheFutureQueuesNothing(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	s := subscribe(t, server, org.key, "https://hooks.example/kourou")
	newTarget(t, server, org).upload(t, server, org.key, newArchive())
	t.Cleanup(func() { unsubscribe(t, server, org.key, s.ID) })

	if got := replay(t, server, org.key, s.ID, time.Now().Add(time.Hour)); got != (subscription.Replayed{}) {
		t.Fatalf("replay = %+v, want nothing queued", got)
	}
}

func TestReplayWithoutSinceIsRefusedNamingThe30DayLimit(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	s := subscribe(t, server, org.key, "https://hooks.example/kourou")

	res := call(t, http.MethodPost, replayURL(server, s.ID), org.key, map[string]any{})

	wantStatus(t, res, http.StatusBadRequest)
	if got, want := decode[map[string]string](t, res), map[string]string{"error": "invalid replay: since must be within the last 30 days"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("body = %v, want %v", got, want)
	}
}

func TestReplayOfAnotherOrganizationsOrAMalformedSubscriptionAnswersLikeAMissingOne(t *testing.T) {
	server := newServer(t)
	owner, other := newTenant(t), newTenant(t)
	foreign := subscribe(t, server, owner.key, "https://hooks.example/owner")
	body := map[string]time.Time{"since": time.Now().Add(-time.Hour)}
	missing := call(t, http.MethodPost, replayURL(server, uuid.NewV7().String()), other.key, body)
	tests := []struct {
		name           string
		subscriptionID string
	}{
		{"another organization's", foreign.ID},
		{"malformed", "not-a-subscription"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := call(t, http.MethodPost, replayURL(server, tt.subscriptionID), other.key, body)

			if got.status != http.StatusNotFound || !bytes.Equal(got.body, missing.body) {
				t.Fatalf("answer = %d %s, want 404 like the missing one's %d %s", got.status, got.body, missing.status, missing.body)
			}
		})
	}
}
