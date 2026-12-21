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

func failingDelivery(t *testing.T, now time.Time) func(eventAt, queuedAt time.Time, retries, attempts int) error {
	t.Helper()
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(receiver.Close)
	deliver := Deliver(oneSubscription{subscription: Subscription{ID: "subscription-1", URL: receiver.URL + "/hook?token=secret", Secret: "shh"}}, nil, receiver.Client(), func() time.Time { return now })
	return func(eventAt, queuedAt time.Time, retries, attempts int) error {
		event, err := json.Marshal(map[string]any{"id": "event-1", "created_at": eventAt})
		if err != nil {
			t.Fatal(err)
		}
		payload, err := json.Marshal(Notification{SubscriptionID: "subscription-1", Event: event, Retries: retries})
		if err != nil {
			t.Fatal(err)
		}
		return deliver(context.Background(), job.Job{ID: "job-1", OrganizationID: "org-1", Payload: payload, Attempts: attempts, QueuedAt: queuedAt})
	}
}

func TestDeliveryFailingItsLastRetryDropsTheNotificationNamingItWithoutItsURL(t *testing.T) {
	now := time.Now()

	err := failingDelivery(t, now)(now.Add(-24*time.Hour), now.Add(-24*time.Hour), DefaultRetries, DefaultRetries+1)

	if want := "gave up: subscription subscription-1, event event-1: subscriber answered 500"; !errors.Is(err, job.ErrGaveUp) || err.Error() != want {
		t.Fatalf("deliver = %v, want %q", err, want)
	}
}

func TestNotificationIsRetriedItsOrganizationsNumberOfTimesThenDropped(t *testing.T) {
	now := time.Now()
	deliver := failingDelivery(t, now)
	tests := []struct {
		name      string
		eventAt   time.Time
		queuedAt  time.Time
		retries   int
		last      int
		lastAfter time.Duration
	}{
		{"11 retries, the last 3 hours after the event", now, now, 11, 11, 3 * time.Hour},
		{"15 retries, the last 2 days after the event", now, now, 15, 15, 48 * time.Hour},
		{"16 retries, the last 3 days after the event since a wait never exceeds a day", now, now, 16, 16, 72 * time.Hour},
		{"queued before the upgrade without a count, 14 retries, the last a day after the event", now, now, 0, 14, 24 * time.Hour},
		{"replayed 2 days after its event, 14 retries, the last a day after the replay", now.Add(-48 * time.Hour), now, 14, 14, 24 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			last := deliver(tt.eventAt, tt.queuedAt, tt.retries, tt.last)
			dropped := deliver(tt.eventAt, tt.queuedAt, tt.retries, tt.last+1)

			if later, ok := errors.AsType[*job.RetryLater](last); !ok || later.After != tt.lastAfter {
				t.Fatalf("attempt %d = %v, want a retry %v after it was queued", tt.last, last, tt.lastAfter)
			}
			if !errors.Is(dropped, job.ErrGaveUp) {
				t.Fatalf("attempt %d = %v, want the notification dropped", tt.last+1, dropped)
			}
		})
	}
}
