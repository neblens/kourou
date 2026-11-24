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
}

func Drain(ctx context.Context, queue Queue, lease time.Duration, handlers map[string]Handler) error {
	kinds := slices.Collect(maps.Keys(handlers))
	for {
		j, ok, err := queue.Claim(ctx, kinds, lease)
		if err != nil || !ok {
			return err
		}
		if err := handlers[j.Kind](ctx, j); err != nil {
			slog.Error("job failed", "id", j.ID, "kind", j.Kind, "attempts", j.Attempts, "error", err)
			if err := queue.Retry(ctx, j.ID, retryDelay(j.Attempts), err.Error()); err != nil {
				return err
			}
			continue
		}
		if err := queue.Done(ctx, j.ID); err != nil {
			return err
		}
	}
}

func retryDelay(attempts int) time.Duration {
	return min(firstRetryDelay<<min(max(attempts-1, 0), 9), maxRetryDelay)
}
