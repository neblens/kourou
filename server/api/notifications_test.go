package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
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
	"time"
	"uuid"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
	"github.com/neblens/kourou/core/domain/subscription"
)

type delivery struct {
	method string
	header http.Header
	body   []byte
}

type receiver struct {
	server  *httptest.Server
	mu      sync.Mutex
	answers []int
	got     []delivery
}

func newReceiver(t *testing.T, answers ...int) *receiver {
	t.Helper()
	return receiveOn(t, httptest.NewTLSServer, answers...)
}

func receiveOn(t *testing.T, serve func(http.Handler) *httptest.Server, answers ...int) *receiver {
	t.Helper()
	rc := &receiver{answers: answers}
	rc.server = serve(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		rc.mu.Lock()
		defer rc.mu.Unlock()
		rc.got = append(rc.got, delivery{r.Method, r.Header.Clone(), body})
		status := http.StatusNoContent
		if len(rc.answers) > 0 {
			status, rc.answers = rc.answers[0], rc.answers[1:]
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(rc.server.Close)
	return rc
}

func (rc *receiver) deliveries() []delivery {
	rc.mu.Lock()
	defer rc.mu.Unlock()
	return slices.Clone(rc.got)
}

func signed(t *testing.T, d delivery, secret string) subscription.Event {
	t.Helper()
	stamp, mac, ok := strings.Cut(d.header.Get("Kourou-Signature"), ",v1=")
	stamp, hasStamp := strings.CutPrefix(stamp, "t=")
	want := hmac.New(sha256.New, []byte(secret))
	want.Write([]byte(stamp + "."))
	want.Write(d.body)
	got, err := hex.DecodeString(mac)
	if !ok || !hasStamp || err != nil || !hmac.Equal(got, want.Sum(nil)) {
		t.Fatalf("signature %q does not sign the body with the subscription secret", d.header.Get("Kourou-Signature"))
	}
	var event subscription.Event
	if err := json.Unmarshal(d.body, &event); err != nil {
		t.Fatalf("decode %s: %v", d.body, err)
	}
	if d.method != http.MethodPost || d.header.Get("Kourou-Event-Id") != event.ID {
		t.Fatalf("delivery = %s with event id %q, want POST naming event %q", d.method, d.header.Get("Kourou-Event-Id"), event.ID)
	}
	return event
}

func onlyEvent(t *testing.T, rc *receiver, secret string) subscription.Event {
	t.Helper()
	got := rc.deliveries()
	if len(got) != 1 {
		t.Fatalf("deliveries = %d, want 1", len(got))
	}
	return signed(t, got[0], secret)
}

func wantNoDelivery(t *testing.T, rc *receiver) {
	t.Helper()
	if got := rc.deliveries(); len(got) != 0 {
		t.Fatalf("deliveries = %d, want none", len(got))
	}
}

func deliverAttempt(t *testing.T, org tenant, subscriptionID string, attempt int, client *http.Client) error {
	t.Helper()
	eventAt := time.Now()
	event, err := json.Marshal(subscription.Event{ID: "event", CreatedAt: eventAt, Model: subscription.Named{ID: uuid.NewV7().String()}})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(subscription.Notification{SubscriptionID: subscriptionID, Event: event})
	if err != nil {
		t.Fatal(err)
	}
	notify := jobHandlers(testConfig, client, func() time.Time { return eventAt })[subscription.KindNotifyUpload]
	return notify(context.Background(), job.Job{OrganizationID: org.id, Kind: subscription.KindNotifyUpload, Payload: payload, Attempts: attempt, QueuedAt: eventAt})
}

func retriedAfter(t *testing.T, err error) time.Duration {
	t.Helper()
	later, ok := errors.AsType[*job.RetryLater](err)
	if !ok {
		t.Fatalf("delivery = %v, want it failed for a retry", err)
	}
	return later.After
}

func subscribeUntilDone(t *testing.T, server *httptest.Server, key, url string) {
	t.Helper()
	s := subscribe(t, server, key, url)
	t.Cleanup(func() { unsubscribe(t, server, key, s.ID) })
}

func usageOf(b model.Build) subscription.Build {
	return subscription.Build{ID: b.ID, Runtime: b.Runtime, Quantization: b.Quantization, Size: b.Size}
}

func TestStoredBuildIsPostedSignedToEverySubscriberNamingItsModelVersionAndBuild(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	first, second := newReceiver(t), newReceiver(t)
	firstSub, secondSub := subscribe(t, server, org.key, first.server.URL), subscribe(t, server, org.key, second.server.URL)
	m := registerModel(t, server, org.key, uniqueName())
	v := createVersion(t, server, org.key, m.ID, "v1")

	b := decode[model.Build](t, buildTarget(server, org, m.ID, v.ID).upload(t, server, org.key, newArchive()))
	drain(t)

	got, other := onlyEvent(t, first, firstSub.Secret), onlyEvent(t, second, secondSub.Secret)
	want := subscription.Event{
		ID:        got.ID,
		Type:      "build.stored",
		CreatedAt: got.CreatedAt,
		Model:     subscription.Named{ID: m.ID, Name: m.Name},
		Version:   subscription.Named{ID: v.ID, Name: v.Name},
		Build:     subscription.StoredBuild{Build: usageOf(b), SHA256: b.SHA256},
		Storage:   got.Storage,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("event = %+v, want %+v", got, want)
	}
	if other.Storage.ComputedAt = got.Storage.ComputedAt; !reflect.DeepEqual(got, other) {
		t.Fatalf("events = %+v and %+v, want the same event for both subscribers, storage computed at each delivery", got, other)
	}
}

func TestNotificationListsEveryVersionWithItsSizeAndTheModelTotalAndNoTag(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	m := registerModel(t, server, org.key, uniqueName())
	v1 := createVersion(t, server, org.key, m.ID, "v1")
	first := decode[model.Build](t, buildTarget(server, org, m.ID, v1.ID).upload(t, server, org.key, newArchive()))
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)
	v2 := createVersion(t, server, org.key, m.ID, "v2")

	second := decode[model.Build](t, buildTarget(server, org, m.ID, v2.ID).upload(t, server, org.key, bigArchive(t, 1000)))
	drain(t)

	got := onlyEvent(t, rc, s.Secret).Storage
	want := subscription.Storage{
		ComputedAt:       got.ComputedAt,
		ModelUsedStorage: first.Size + second.Size,
		Versions: []subscription.VersionUsage{
			{ID: v2.ID, Name: "v2", UsedStorage: second.Size, Builds: []subscription.Build{usageOf(second)}},
			{ID: v1.ID, Name: "v1", UsedStorage: first.Size, Builds: []subscription.Build{usageOf(first)}},
		},
		Tags: []model.TagTotal{},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("storage = %+v, want %+v", got, want)
	}
}

func TestNotificationTagTotalsEqualTheTagStorage(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	tg := newTarget(t, server, org)
	setTag(t, server, org.key, tg.modelID, "project", "acme")
	setTag(t, server, org.key, tg.modelID, "site", "lyon")
	setTagLimit(t, server, org.key, "project", "acme", 1<<30)
	sibling := newTarget(t, server, org)
	setTag(t, server, org.key, sibling.modelID, "project", "acme")
	sibling.upload(t, server, org.key, newArchive())
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)

	tg.upload(t, server, org.key, newArchive())
	drain(t)

	got := onlyEvent(t, rc, s.Secret).Storage.Tags
	project, site := tagStorage(t, server, org.key, "project", "acme"), tagStorage(t, server, org.key, "site", "lyon")
	want := []model.TagTotal{
		{Key: "project", Value: "acme", UsedStorage: project.UsedStorage, StorageLimit: project.StorageLimit},
		{Key: "site", Value: "lyon", UsedStorage: site.UsedStorage, StorageLimit: site.StorageLimit},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tags = %+v, want %+v", got, want)
	}
}

func TestSubscriberFailingOnceIsRetriedWithAFreshSignatureUntilItReceivesTheNotification(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	rc := newReceiver(t, http.StatusServiceUnavailable)
	s := subscribe(t, server, org.key, rc.server.URL)
	tg := newTarget(t, server, org)
	tg.upload(t, server, org.key, newArchive())
	queue := &retryAtOnce{Queue: testConfig.Jobs}

	drainWith(t, queue, jobHandlers(testConfig, testWebhooks, time.Now))

	got := rc.deliveries()
	if len(got) != 2 || queue.retried != 1 {
		t.Fatalf("deliveries = %d, retries = %d, want 2 and 1", len(got), queue.retried)
	}
	failed, recovered := signed(t, got[0], s.Secret), signed(t, got[1], s.Secret)
	if failed.Storage.ComputedAt = recovered.Storage.ComputedAt; !reflect.DeepEqual(failed, recovered) {
		t.Fatalf("events = %+v then %+v, want the same event resent with its storage computed again", failed, recovered)
	}
}

func TestFailedNotificationIsRetriedAtTimesDoublingUpToADayAfterItsEvent(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	rc := newReceiver(t, slices.Repeat([]int{http.StatusServiceUnavailable}, 5)...)
	s := subscribe(t, server, org.key, rc.server.URL)
	tests := []struct {
		name    string
		attempt int
		want    time.Duration
	}{
		{"first retry", 1, 10546875 * time.Microsecond},
		{"second retry", 2, 21093750 * time.Microsecond},
		{"ninth retry", 9, 45 * time.Minute},
		{"thirteenth retry", 13, 12 * time.Hour},
		{"last retry", 14, 24 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := retriedAfter(t, deliverAttempt(t, org, s.ID, tt.attempt, testWebhooks)); got != tt.want {
				t.Fatalf("retry after attempt %d = %v after the event, want %v", tt.attempt, got, tt.want)
			}
		})
	}
}

func TestDeletedSubscriptionReceivesNothing(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)
	newTarget(t, server, org).upload(t, server, org.key, newArchive())

	unsubscribe(t, server, org.key, s.ID)
	drain(t)

	wantNoDelivery(t, rc)
}

func TestUploadCanceledDuringItsTransferIsPostedAsCanceledAndNeverAsStored(t *testing.T) {
	storage := &cancelDuring{Storage: testBucket, step: "after its file is completed"}
	cfg := testConfig
	cfg.Storage = everywhere(storage)
	server := newServerWith(t, cfg)
	org := newTenant(t)
	rc := newReceiver(t)
	s := subscribe(t, server, org.key, rc.server.URL)
	tg := newTarget(t, server, org)
	archive := newArchive()
	links := tg.start(t, org.key, archive)
	storage.cancel = func(ctx context.Context) error {
		return model.Cancel(ctx, cfg.Models, org.id, model.FileRef{ModelID: tg.modelID, VersionID: tg.versionID, BuildID: links.ID})
	}

	res := put(t, server, links.URL, archive)
	drain(t)

	wantCanceled(t, res)
	if got := onlyEvent(t, rc, s.Secret); got.Type != "upload.canceled" || got.Reason != "canceled" || got.Build.ID != links.ID {
		t.Fatalf("event = %+v, want upload.canceled of build %s for reason canceled", got, links.ID)
	}
}

func TestSubscriberInAnHTTPRangeReceivesTheSignedNotificationOverHTTPOrHTTPS(t *testing.T) {
	server := newServer(t)
	httpRangeOnly := trustingTestReceivers(webhookClient(nil, testLoopback))
	tests := []struct {
		name  string
		serve func(http.Handler) *httptest.Server
	}{
		{"plain http", httptest.NewServer},
		{"https", httptest.NewTLSServer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			rc := receiveOn(t, tt.serve)
			s := subscribe(t, server, org.key, rc.server.URL)

			if err := deliverAttempt(t, org, s.ID, 1, httpRangeOnly); err != nil {
				t.Fatalf("delivery = %v, want delivered", err)
			}
			onlyEvent(t, rc, s.Secret)
		})
	}
}

func TestRefusedDeliveryReachesNobodyAndFailsForARetry(t *testing.T) {
	server := newServer(t)
	redirectTo := func(t *testing.T, url string) string {
		redirecting := httptest.NewTLSServer(http.RedirectHandler(url, http.StatusTemporaryRedirect))
		t.Cleanup(redirecting.Close)
		return redirecting.URL
	}
	direct := func(_ *testing.T, url string) string { return url }
	tests := []struct {
		name       string
		serve      func(http.Handler) *httptest.Server
		subscriber func(t *testing.T, url string) string
		client     *http.Client
	}{
		{"redirect not followed", httptest.NewTLSServer, redirectTo, testWebhooks},
		{"loopback outside the allowed ranges", httptest.NewTLSServer, direct, trustingTestReceivers(webhookClient(nil, nil))},
		{"plain http in a range opened to https only", httptest.NewServer, direct, testWebhooks},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			org := newTenant(t)
			rc := receiveOn(t, tt.serve)
			s := subscribe(t, server, org.key, tt.subscriber(t, rc.server.URL))

			err := deliverAttempt(t, org, s.ID, 1, tt.client)

			retriedAfter(t, err)
			wantNoDelivery(t, rc)
		})
	}
}

type signalPurge struct {
	model.Storage
	prefix string
	purged chan struct{}
}

func (s *signalPurge) Delete(ctx context.Context, keys ...string) error {
	err := s.Storage.Delete(ctx, keys...)
	if strings.HasPrefix(keys[0], s.prefix) {
		select {
		case s.purged <- struct{}{}:
		default:
		}
	}
	return err
}

func TestFilePurgeRunsWhileADeliveryToAHangingSubscriberIsInProgress(t *testing.T) {
	server := newServer(t)
	org := newTenant(t)
	started, release := make(chan struct{}, 1), make(chan struct{})
	hanging := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(hanging.Close)
	t.Cleanup(func() { close(release) })
	subscribeUntilDone(t, server, org.key, hanging.URL)
	tg := newTarget(t, server, org)
	tg.upload(t, server, org.key, newArchive())
	storage := &signalPurge{Storage: testBucket, prefix: tg.prefix, purged: make(chan struct{}, 1)}
	cfg := testConfig
	cfg.Storage = everywhere(storage)
	ctx, cancel := context.WithCancel(context.Background())
	var loops sync.WaitGroup
	t.Cleanup(func() { cancel(); loops.Wait() })
	loops.Go(func() {
		runJobs(ctx, cfg.Logs, cfg.Jobs, time.Millisecond, jobLease, jobHandlers(cfg, testWebhooks, time.Now))
	})
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("delivery to the hanging subscriber never started")
	}

	wantStatus(t, call(t, http.MethodDelete, modelURL(server, tg.modelID), org.key, nil), http.StatusNoContent)

	select {
	case <-storage.purged:
	case <-time.After(5 * time.Second):
		t.Fatal("file purge waited behind the hanging delivery")
	}
}
