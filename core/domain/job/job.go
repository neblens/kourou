package job

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"

	"github.com/neblens/kourou/core/telemetry"
)

const (
	scope = "github.com/neblens/kourou/core/domain/job"

	firstRetryDelay = 10 * time.Second
	maxRetryDelay   = 24 * time.Hour

	MaxRunningPerOrganization = 2
	SweepInterval             = 10 * time.Minute
)

type Job struct {
	ID             string
	OrganizationID string
	Kind           string
	Payload        json.RawMessage
	Attempts       int
	QueuedAt       time.Time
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

func Drain(ctx context.Context, logs log.LoggerProvider, queue Queue, lease time.Duration, handlers map[string]Handler) error {
	logger := logs.Logger(scope)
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
			err = fail(context.WithoutCancel(ctx), logger, queue, j, err)
		}
		if err != nil {
			return err
		}
	}
}

func fail(ctx context.Context, logger log.Logger, queue Queue, j Job, cause error) error {
	attrs := []attribute.KeyValue{attribute.String("id", j.ID), attribute.String("kind", j.Kind), attribute.String("organization", j.OrganizationID), attribute.Int("attempts", j.Attempts), telemetry.ErrorAttr(cause)}
	if errors.Is(cause, ErrGaveUp) {
		telemetry.Warn(ctx, logger, "job dropped", attrs...)
		return queue.Done(ctx, j.ID)
	}
	telemetry.Error(ctx, logger, "job failed", attrs...)
	delay := retryDelay(j.Attempts)
	if later, ok := errors.AsType[*RetryLater](cause); ok {
		delay = later.After
	}
	return queue.Retry(ctx, j.ID, delay, cause.Error())
}

func Run(ctx context.Context, logs log.LoggerProvider, queue Queue, interval, lease time.Duration, handlers map[string]Handler) {
	Every(ctx, logs, interval, "run jobs", func(ctx context.Context) error { return Drain(ctx, logs, queue, lease, handlers) })
}

func Every(ctx context.Context, logs log.LoggerProvider, interval time.Duration, task string, run func(context.Context) error) {
	logger := logs.Logger(scope)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := run(ctx); err != nil {
				telemetry.Error(ctx, logger, task, telemetry.ErrorAttr(err))
			}
		}
	}
}

func retryDelay(attempts int) time.Duration {
	return min(firstRetryDelay<<min(max(attempts-1, 0), 14), maxRetryDelay)
}
