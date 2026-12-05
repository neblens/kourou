package local

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/neblens/kourou/core/domain/model"
)

const (
	maxStderr = 1 << 20
	waitDelay = time.Second
)

type Runner struct {
	script string
	jobs   string
}

func New(script, jobs string) *Runner {
	return &Runner{script: script, jobs: jobs}
}

func (r *Runner) Run(ctx context.Context, job string, _ model.Limits) error {
	script, err := filepath.Abs(r.script)
	if err != nil {
		return fmt.Errorf("find runner script: %w", err)
	}
	if _, err := os.Stat(script); err != nil {
		return fmt.Errorf("find runner script: %w", err)
	}
	dir, err := filepath.Abs(filepath.Join(r.jobs, job))
	if err != nil {
		return fmt.Errorf("find job directory: %w", err)
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		return fmt.Errorf("find python3: %w", err)
	}
	stderr := &capped{limit: maxStderr}
	cmd := exec.CommandContext(ctx, python, "-I", script, filepath.Join(dir, "in"), filepath.Join(dir, "out"))
	cmd.Env = []string{}
	cmd.Dir = "/"
	cmd.Stderr = stderr
	cmd.WaitDelay = waitDelay
	err = cmd.Run()
	switch exit, stopped := errors.AsType[*exec.ExitError](err); {
	case ctx.Err() != nil:
		return fmt.Errorf("run runner: %w", ctx.Err())
	case stopped:
		return model.RunnerStopped(exit.ExitCode(), stderr.buf.Bytes())
	case err != nil:
		return fmt.Errorf("run runner: %w", err)
	}
	return nil
}

type capped struct {
	buf   bytes.Buffer
	limit int
}

func (c *capped) Write(p []byte) (int, error) {
	c.buf.Write(p[:min(len(p), max(0, c.limit-c.buf.Len()))])
	return len(p), nil
}
