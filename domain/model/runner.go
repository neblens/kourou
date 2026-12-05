package model

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
)

const maxStderr = 4 << 10

var ErrRunnerFailed = errors.New("runner stopped")

type Limits struct {
	CPUs   int64
	Memory int64
	Pids   int64
}

type RunnerBackend interface {
	Run(ctx context.Context, job string, limits Limits) error
}

func RunnerStopped(status int, stderr []byte) error {
	slog.Warn("runner stopped", "status", status, "stderr", string(stderr[max(0, len(stderr)-maxStderr):]))
	return fmt.Errorf("%w with status %d", ErrRunnerFailed, status)
}

func runJob(ctx context.Context, runner RunnerBackend, stopped, id string, limit time.Duration, limits Limits) (string, error) {
	runCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	err := runner.Run(runCtx, id, limits)
	switch {
	case errors.Is(err, ErrRunnerFailed):
		return strings.Replace(err.Error(), ErrRunnerFailed.Error(), stopped, 1), nil
	case errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil:
		return fmt.Sprintf("%s: over the %d minute time limit", stopped, int(limit.Minutes())), nil
	}
	return "", err
}
