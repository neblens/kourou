package rest

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"
)

func init() { rateLimitDelay = time.Millisecond }

type limitedAPI struct {
	limited    int
	retryAfter string
	status     int
	bodies     []string
}

func (a *limitedAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	a.bodies = append(a.bodies, string(body))
	if len(a.bodies) <= a.limited {
		if a.retryAfter != "" {
			w.Header().Set("Retry-After", a.retryAfter)
		}
		w.WriteHeader(a.status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "too many requests, retry later"})
		return
	}
	_, _ = w.Write(body)
}

func newLimitedClient(t *testing.T, a *limitedAPI) Client {
	t.Helper()
	server := httptest.NewServer(a)
	t.Cleanup(server.Close)
	return Client{URL: server.URL, HTTP: server.Client()}
}

type echo struct {
	Name string `json:"name"`
}

func TestRateLimitedRequestIsResentWithItsBodyAfterRetryAfter(t *testing.T) {
	a := &limitedAPI{limited: 1, retryAfter: "0", status: http.StatusTooManyRequests}
	c := newLimitedClient(t, a)
	var got echo

	err := c.Do(t.Context(), http.MethodPost, []string{"models"}, nil, echo{"vision"}, &got)

	if err != nil || got != (echo{"vision"}) || len(a.bodies) != 2 || a.bodies[0] != a.bodies[1] {
		t.Fatalf("got %+v (%v) after bodies %q, want the model echoed after the same body sent twice", got, err, a.bodies)
	}
}

func TestRequestStillRateLimitedAfterThreeRetriesReturnsTheRefusal(t *testing.T) {
	a := &limitedAPI{limited: 10, retryAfter: "0", status: http.StatusTooManyRequests}
	c := newLimitedClient(t, a)

	err := c.Do(t.Context(), http.MethodGet, []string{"models"}, nil, nil, nil)

	var refused *Error
	want := Error{Status: http.StatusTooManyRequests, Message: "too many requests, retry later"}
	if !errors.As(err, &refused) || !reflect.DeepEqual(*refused, want) || len(a.bodies) != 4 {
		t.Fatalf("err = %v after %d requests, want %+v after 4", err, len(a.bodies), want)
	}
}

func TestRateLimitedRequestStopsWaitingWhenItsContextEnds(t *testing.T) {
	c := newLimitedClient(t, &limitedAPI{limited: 1, retryAfter: "1", status: http.StatusTooManyRequests})
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()

	err := c.Do(ctx, http.MethodGet, []string{"models"}, nil, nil, nil)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want the context deadline while waiting Retry-After", err)
	}
}

func TestRateLimitedRequestWithoutRetryAfterWaitsTheDefaultDelay(t *testing.T) {
	rateLimitDelay = 50 * time.Millisecond
	t.Cleanup(func() { rateLimitDelay = time.Millisecond })
	c := newLimitedClient(t, &limitedAPI{limited: 1, status: http.StatusTooManyRequests})
	start := time.Now()

	err := c.Do(t.Context(), http.MethodGet, []string{"models"}, nil, nil, nil)

	if elapsed := time.Since(start); err != nil || elapsed < rateLimitDelay {
		t.Fatalf("answered %v after %v, want success after at least %v", err, elapsed, rateLimitDelay)
	}
}

func TestOnlyRateLimitedRequestsAreRetried(t *testing.T) {
	a := &limitedAPI{limited: 1, retryAfter: "0", status: http.StatusServiceUnavailable}
	c := newLimitedClient(t, a)

	err := c.Do(t.Context(), http.MethodGet, []string{"models"}, nil, nil, nil)

	var refused *Error
	if !errors.As(err, &refused) || refused.Status != http.StatusServiceUnavailable || len(a.bodies) != 1 {
		t.Fatalf("err = %v after %d requests, want status 503 after one", err, len(a.bodies))
	}
}

func TestRateLimitedRequestAskedToWaitOverAMinuteReturnsTheRefusalAtOnce(t *testing.T) {
	a := &limitedAPI{limited: 1, retryAfter: "3600", status: http.StatusTooManyRequests}
	c := newLimitedClient(t, a)

	err := c.Do(t.Context(), http.MethodGet, []string{"models"}, nil, nil, nil)

	var refused *Error
	want := Error{Status: http.StatusTooManyRequests, Message: "too many requests, retry later", RetryAfter: time.Hour}
	if !errors.As(err, &refused) || !reflect.DeepEqual(*refused, want) || len(a.bodies) != 1 {
		t.Fatalf("err = %v after %d requests, want %+v after one", err, len(a.bodies), want)
	}
}

func TestRateLimitWaitEndsAtTheCallDelay(t *testing.T) {
	c := newLimitedClient(t, &limitedAPI{limited: 1, retryAfter: "30", status: http.StatusTooManyRequests})
	c.Timeout = 50 * time.Millisecond
	start := time.Now()

	err := c.Do(t.Context(), http.MethodGet, []string{"models"}, nil, nil, nil)

	if elapsed := time.Since(start); !errors.Is(err, context.DeadlineExceeded) || elapsed > time.Second {
		t.Fatalf("answered %v after %v, want the deadline at %v", err, elapsed, c.Timeout)
	}
}

func TestListingWhosePagesTogetherExceedTheDelayTimesOut(t *testing.T) {
	next := map[string]string{"": "1", "1": "2", "2": ""}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(40 * time.Millisecond):
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": []echo{{"vision"}}, "next": next[r.URL.Query().Get("after")]})
	}))
	t.Cleanup(server.Close)

	got, err := All[echo](t.Context(), Client{URL: server.URL, HTTP: server.Client(), Timeout: 100 * time.Millisecond}, []string{"models"}, nil)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("listed %+v (%v), want the deadline over three pages of 40ms each", got, err)
	}
}

func TestListingStopsWithAnErrorWhenAPageDoesNotMoveForward(t *testing.T) {
	tests := []struct {
		name string
		page string
	}{
		{"next repeats the after sent", `{"items": [{"name": "vision"}], "next": "same"}`},
		{"an empty page with a next", `{"items": [], "next": "more"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("after") == "" {
					_, _ = io.WriteString(w, `{"items": [{"name": "first"}], "next": "same"}`)
					return
				}
				_, _ = io.WriteString(w, tt.page)
			}))
			t.Cleanup(server.Close)

			got, err := All[echo](t.Context(), Client{URL: server.URL, HTTP: server.Client()}, []string{"models"}, nil)

			if err == nil {
				t.Fatalf("listed %+v, want an error", got)
			}
		})
	}
}
