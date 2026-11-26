package model

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
)

const maxStderr = 4 << 10

var ErrRunnerFailed = errors.New("check stopped")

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
