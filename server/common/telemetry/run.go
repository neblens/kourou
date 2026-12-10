package telemetry

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/neblens/kourou/core/telemetry"
)

const (
	flushTimeout = 5 * time.Second
	exitFailed   = 1
)

func Run(ctx context.Context, cfg Config, run func(context.Context, Providers) error) int {
	providers, shutdown, err := Setup(ctx, cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, cfg.Service+" stopped:", err)
		return exitFailed
	}
	code := 0
	if err := run(ctx, providers); err != nil {
		fmt.Fprintln(os.Stderr, cfg.Service+" stopped:", err)
		telemetry.Error(ctx, providers.Logs.Logger("github.com/neblens/kourou/server/common/telemetry"), cfg.Service+" stopped", telemetry.ErrorAttr(err))
		code = exitFailed
	}
	flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flushTimeout)
	defer cancel()
	if err := shutdown(flushCtx); err != nil {
		fmt.Fprintln(os.Stderr, "flush telemetry:", err)
	}
	return code
}
