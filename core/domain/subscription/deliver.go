package subscription

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/neblens/kourou/core/domain/job"
	"github.com/neblens/kourou/core/domain/model"
)

const (
	firstRetry       = 24 * time.Hour >> 13
	maxRetryWait     = 24 * time.Hour
	maxResponseBytes = 4 << 10
)

func Deliver(repo Repository, keys model.Keys, client *http.Client, now func() time.Time) job.Handler {
	return func(ctx context.Context, j job.Job) error {
		var n Notification
		if err := json.Unmarshal(j.Payload, &n); err != nil {
			return fmt.Errorf("decode notification: %w", err)
		}
		var event Event
		if err := json.Unmarshal(n.Event, &event); err != nil {
			return fmt.Errorf("decode event: %w", err)
		}
		err := notify(ctx, repo, keys, client, j.OrganizationID, n, event, now())
		if err == nil {
			return nil
		}
		return retryOrDrop(fmt.Errorf("subscription %s, event %s: %w", n.SubscriptionID, event.ID, err), j.QueuedAt, j.Attempts, cmp.Or(n.Retries, DefaultRetries), now())
	}
}

func notify(ctx context.Context, repo Repository, keys model.Keys, client *http.Client, organizationID string, n Notification, event Event, at time.Time) error {
	s, err := repo.Get(ctx, organizationID, n.SubscriptionID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.WrappedSecret != "" {
		secret, err := model.Unwrap(ctx, keys, s.WrappedSecret)
		if err != nil {
			return fmt.Errorf("unwrap subscription secret: %w", err)
		}
		s.Secret = string(secret)
	}
	if event.Storage, err = repo.Storage(ctx, organizationID, event.Model.ID, n.DeletedTags); err != nil {
		return err
	}
	event.Storage.ComputedAt = at.UTC()
	body, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("encode event: %w", err)
	}
	return post(ctx, client, s, event.ID, body, at)
}

func retryOrDrop(err error, queuedAt time.Time, attempts, retries int, now time.Time) error {
	if attempts > retries {
		return job.GiveUp(err)
	}
	next := queuedAt.Add(RetryAfterEvent(attempts))
	return &job.RetryLater{Err: err, After: max(next.Sub(now), 0)}
}

func RetryAfterEvent(retry int) time.Duration {
	at := firstRetry
	// each wait doubles the time since the event but never exceeds a day, so retry 14 runs a day after it and retry 16 three days
	for range retry - 1 {
		at += min(at, maxRetryWait)
	}
	return at
}

func post(ctx context.Context, client *http.Client, s Subscription, eventID string, body []byte, at time.Time) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("notify subscriber: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Kourou-Event-Id", eventID)
	req.Header.Set("Kourou-Signature", signature(s.Secret, at, body))
	res, err := client.Do(req)
	if urlErr, ok := errors.AsType[*url.Error](err); ok {
		err = urlErr.Err
	}
	if err != nil {
		return fmt.Errorf("notify subscriber: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if _, err := io.Copy(io.Discard, io.LimitReader(res.Body, maxResponseBytes)); err != nil {
		return fmt.Errorf("read subscriber answer: %w", err)
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("subscriber answered %d", res.StatusCode)
	}
	return nil
}

func signature(secret string, at time.Time, body []byte) string {
	stamp := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	return "t=" + stamp + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}
