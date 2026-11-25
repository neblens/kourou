package job

import (
	"context"
	"encoding/json"
	"log/slog"
	"maps"
	"slices"
	"time"
)

const (
	firstRetryDelay = 10 * time.Second
	maxRetryDelay   = time.Hour
)

type Job struct {
	ID             string
	OrganisationID string
	Kind           string
	Payload        json.RawMessage
	Attempts       int
}

type Handler func(ctx context.Context, j Job) error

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
			slog.Error("job failed", "id", j.ID, "kind", j.Kind, "attempts", j.Attempts, "error", err)
			err = queue.Retry(context.WithoutCancel(ctx), j.ID, retryDelay(j.Attempts), err.Error())
		}
		if err != nil {
			return err
		}
	}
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
	return min(firstRetryDelay<<min(max(attempts-1, 0), 9), maxRetryDelay)
}
