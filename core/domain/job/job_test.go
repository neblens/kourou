package job

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.opentelemetry.io/otel/log/noop"
)

type oneJobQueue struct {
	job     Job
	claimed bool
	done    bool
	delay   time.Duration
}

func (q *oneJobQueue) Claim(context.Context, []string, time.Duration) (Job, bool, error) {
	if q.claimed {
		return Job{}, false, nil
	}
	q.claimed = true
	return q.job, true, nil
}

func (q *oneJobQueue) Done(context.Context, string) error { q.done = true; return nil }

func (q *oneJobQueue) Retry(_ context.Context, _ string, delay time.Duration, _ string) error {
	q.delay = delay
	return nil
}

func (q *oneJobQueue) Release(context.Context, string) error { return nil }

func drainFailing(t *testing.T, cause error) *oneJobQueue {
	t.Helper()
	q := &oneJobQueue{job: Job{ID: "job", Kind: "kind", Attempts: 1}}
	err := Drain(context.Background(), noop.NewLoggerProvider(), q, time.Minute, map[string]Handler{"kind": func(context.Context, Job) error { return cause }})
	if err != nil {
		t.Fatalf("drain = %v", err)
	}
	return q
}

func TestFailedJobIsRetriedAfterTheDelayItsHandlerAsks(t *testing.T) {
	q := drainFailing(t, &RetryLater{Err: errors.New("receiver down"), After: time.Hour})

	if q.done || q.delay != time.Hour {
		t.Fatalf("done = %v, retry delay = %v, want kept and retried after %v", q.done, q.delay, time.Hour)
	}
}

func TestJobItsHandlerGivesUpOnIsRemoved(t *testing.T) {
	q := drainFailing(t, GiveUp(errors.New("receiver down")))

	if !q.done || q.delay != 0 {
		t.Fatalf("done = %v, retry delay = %v, want removed without a retry", q.done, q.delay)
	}
}
