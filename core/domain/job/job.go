package job

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"time"
)

const (
	firstRetryDelay = 10 * time.Second
	maxRetryDelay   = 24 * time.Hour

	MaxRunningPerOrganisation = 2
)

type Job struct {
	ID             string
	OrganisationID string
	Kind           string
	Payload        json.RawMessage
	Attempts       int
}

type Handler func(ctx context.Context, j Job) error

var ErrGaveUp = errors.New("gave up")

type RetryLater struct {
	Err   error
	After time.Duration
}

func (r *RetryLater) Error() string { return r.Err.Error() }

func (r *RetryLater) Unwrap() error { return r.Err }

func GiveUp(err error) error {
	return fmt.Errorf("%w: %w", ErrGaveUp, err)
}

type Queue interface {
	Claim(ctx context.Context, kinds []string, lease time.Duration) (Job, bool, error)
	Done(ctx context.Context, id string) error
	Retry(ctx context.Context, id string, delay time.Duration, reason string) error
	Release(ctx context.Context, id string) error
}

func Drain(ctx context.Context, queue Queue, lease time.Duration, handlers map[string]Handler) error {
	kinds := slices.Collect(maps.Keys(handlers))
	for {
		j, ok, err := queue.Claim(ctx, kinds, lease)
		if err != nil || !ok {
			return err
		}
		err = handlers[j.Kind](ctx, j)
		switch {
		case err == nil:
			err = queue.Done(ctx, j.ID)
		case ctx.Err() != nil:
			return queue.Release(context.WithoutCancel(ctx), j.ID)
		default:
			err = fail(context.WithoutCancel(ctx), queue, j, err)
		}
		if err != nil {
			return err
		}
	}
}

func fail(ctx context.Context, queue Queue, j Job, cause error) error {
	if errors.Is(cause, ErrGaveUp) {
		slog.Warn("job dropped", "id", j.ID, "kind", j.Kind, "attempts", j.Attempts, "error", cause)
		return queue.Done(ctx, j.ID)
	}
	slog.Error("job failed", "id", j.ID, "kind", j.Kind, "attempts", j.Attempts, "error", cause)
	delay := retryDelay(j.Attempts)
	if later, ok := errors.AsType[*RetryLater](cause); ok {
		delay = later.After
	}
	return queue.Retry(ctx, j.ID, delay, cause.Error())
}

func Run(ctx context.Context, queue Queue, interval, lease time.Duration, handlers map[string]Handler) {
	Every(ctx, interval, "run jobs", func(ctx context.Context) error { return Drain(ctx, queue, lease, handlers) })
}

func Every(ctx context.Context, interval time.Duration, task string, run func(context.Context) error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := run(ctx); err != nil {
				slog.Error(task, "error", err)
			}
		}
	}
}

func retryDelay(attempts int) time.Duration {
	return min(firstRetryDelay<<min(max(attempts-1, 0), 14), maxRetryDelay)
}
