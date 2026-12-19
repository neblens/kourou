package subscription

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/neblens/kourou/core/domain/job"
)

type oneSubscription struct {
	Repository
	subscription Subscription
}

func (r oneSubscription) Get(context.Context, string, string) (Subscription, error) {
	return r.subscription, nil
}

func (r oneSubscription) Storage(context.Context, string, string, map[string]string) (Storage, error) {
	return Storage{}, nil
}

func TestDeliveryFailingItsLastRetryDropsTheNotificationNamingItWithoutItsURL(t *testing.T) {
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(receiver.Close)
	now := time.Now()
	event, err := json.Marshal(map[string]any{"id": "event-1", "created_at": now.Add(-eventLifetime)})
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(Notification{SubscriptionID: "subscription-1", Event: event})
	if err != nil {
		t.Fatal(err)
	}
	deliver := Deliver(oneSubscription{subscription: Subscription{ID: "subscription-1", URL: receiver.URL + "/hook?token=secret", Secret: "shh"}}, receiver.Client(), func() time.Time { return now })

	err = deliver(context.Background(), job.Job{ID: "job-1", OrganizationID: "org-1", Payload: payload, Attempts: lastRetry + 1})

	if want := "gave up: subscription subscription-1, event event-1: subscriber answered 500"; !errors.Is(err, job.ErrGaveUp) || err.Error() != want {
		t.Fatalf("deliver = %v, want %q", err, want)
	}
}
