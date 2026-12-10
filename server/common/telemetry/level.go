package telemetry

import (
	"context"
	"fmt"
	"strings"

	"go.opentelemetry.io/otel/log"
	sdklog "go.opentelemetry.io/otel/sdk/log"
)

var levels = map[string]log.Severity{
	"debug": log.SeverityDebug,
	"info":  log.SeverityInfo,
	"warn":  log.SeverityWarn,
	"error": log.SeverityError,
}

func parseLevel(setting, value string) (log.Severity, error) {
	if value == "" {
		return log.SeverityInfo, nil
	}
	level, ok := levels[strings.ToLower(value)]
	if !ok {
		return 0, fmt.Errorf("%s %q is unknown: use debug, info, warn or error", setting, value)
	}
	return level, nil
}

type minSeverity struct {
	sdklog.Processor
	min log.Severity
}

func (p minSeverity) Enabled(ctx context.Context, param sdklog.EnabledParameters) bool {
	return param.Severity >= p.min && p.Processor.Enabled(ctx, param)
}

func (p minSeverity) OnEmit(ctx context.Context, r *sdklog.Record) error {
	if r.Severity() < p.min {
		return nil
	}
	return p.Processor.OnEmit(ctx, r)
}
