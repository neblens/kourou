package job

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/log/noop"
)

type oneJobQueue struct {
	job       Job
	renewTime time.Duration
	refusal   error

	mu             sync.Mutex
	hiddenUntil    time.Time
	done, released bool
	delay          time.Duration
}

func (q *oneJobQueue) Claim(_ context.Context, _ []string, lease time.Duration) (Job, bool, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.done || time.Now().Before(q.hiddenUntil) {
		return Job{}, false, nil
	}
	q.hiddenUntil = time.Now().Add(lease)
	return q.job, true, nil
}

func (q *oneJobQueue) Renew(ctx context.Context, _ string, _ time.Time, lease time.Duration) (time.Time, error) {
	select {
	case <-ctx.Done():
		return time.Time{}, ctx.Err()
	case <-time.After(q.renewTime):
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.refusal != nil {
		return time.Time{}, q.refusal
	}
	q.hiddenUntil = time.Now().Add(lease)
	return q.hiddenUntil, nil
}

func (q *oneJobQueue) Done(context.Context, string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.done = true
	return nil
}

func (q *oneJobQueue) Retry(_ context.Context, _ string, delay time.Duration, _ string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.delay, q.hiddenUntil = delay, time.Now().Add(delay)
	return nil
}

func (q *oneJobQueue) Release(context.Context, string) error { q.released = true; return nil }

func drain(ctx context.Context, q *oneJobQueue, handle func(context.Context) error) error {
	return Drain(ctx, noop.NewLoggerProvider(), q, time.Minute, map[string]Handler{"kind": func(ctx context.Context, _ Job) error { return handle(ctx) }})
}

func newOneJobQueue() *oneJobQueue {
	return &oneJobQueue{job: Job{ID: "job", Kind: "kind", Attempts: 1}}
}

func drainFailing(t *testing.T, cause error) *oneJobQueue {
	t.Helper()
	q := newOneJobQueue()
	if err := drain(context.Background(), q, func(context.Context) error { return cause }); err != nil {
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

func TestJobOutlastingItsLeaseRunsOnceAndIsRemoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newOneJobQueue()
		var runs atomic.Int32
		slow := func(context.Context) error {
			runs.Add(1)
			time.Sleep(3 * time.Minute)
			return nil
		}
		var first sync.WaitGroup
		first.Go(func() {
			if err := drain(t.Context(), q, slow); err != nil {
				t.Errorf("first consumer = %v", err)
			}
		})
		time.Sleep(2 * time.Minute)

		err := drain(t.Context(), q, slow)
		first.Wait()

		if err != nil || runs.Load() != 1 || !q.done {
			t.Fatalf("second consumer = %v, runs = %d, done = %v, want one run and the job removed", err, runs.Load(), q.done)
		}
	})
}

func TestJobWhoseClaimIsNotRenewedIsCanceledAndLeftUntouched(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newOneJobQueue()
		q.refusal = ErrClaimLost
		canceled := false

		err := drain(t.Context(), q, func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				canceled = true
			case <-time.After(time.Minute):
			}
			return ctx.Err()
		})

		if !errors.Is(err, ErrClaimLost) || !canceled || q.done || q.released || q.delay != 0 {
			t.Fatalf("drain = %v, canceled = %v, done = %v, released = %v, retry delay = %v, want %v, canceled and no outcome", err, canceled, q.done, q.released, q.delay, ErrClaimLost)
		}
	})
}

func TestRenewalInFlightNeverOverwritesTheRetryDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newOneJobQueue()
		q.renewTime = 10 * time.Second
		err := drain(t.Context(), q, func(context.Context) error {
			time.Sleep(25 * time.Second)
			return &RetryLater{Err: errors.New("receiver down"), After: time.Hour}
		})
		time.Sleep(30 * time.Minute)

		_, early, _ := q.Claim(t.Context(), nil, time.Minute)

		if err != nil || early {
			t.Fatalf("drain = %v, claimed before its retry delay = %v, want false", err, early)
		}
	})
}

func TestShutdownDuringARenewalReleasesTheJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		q := newOneJobQueue()
		q.renewTime = 10 * time.Second
		ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
		defer cancel()

		err := drain(ctx, q, func(ctx context.Context) error {
			<-ctx.Done()
			return ctx.Err()
		})

		if err != nil || !q.released || q.done || q.delay != 0 {
			t.Fatalf("drain = %v, released = %v, done = %v, retry delay = %v, want released only", err, q.released, q.done, q.delay)
		}
	})
}
