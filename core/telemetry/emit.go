package telemetry

import (
	"context"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
)

func Info(ctx context.Context, l log.Logger, msg string, attrs ...attribute.KeyValue) {
	emit(ctx, l, log.SeverityInfo, msg, attrs)
}

func Warn(ctx context.Context, l log.Logger, msg string, attrs ...attribute.KeyValue) {
	emit(ctx, l, log.SeverityWarn, msg, attrs)
}

func Error(ctx context.Context, l log.Logger, msg string, attrs ...attribute.KeyValue) {
	emit(ctx, l, log.SeverityError, msg, attrs)
}

func ErrorAttr(err error) attribute.KeyValue {
	return attribute.String("error", err.Error())
}

func emit(ctx context.Context, l log.Logger, severity log.Severity, msg string, attrs []attribute.KeyValue) {
	if !l.Enabled(ctx, log.EnabledParameters{Severity: severity}) {
		return
	}
	var r log.Record
	r.SetTimestamp(time.Now())
	r.SetSeverity(severity)
	r.SetSeverityText(severity.String())
	r.SetBody(attribute.StringValue(msg))
	r.AddAttributes(attrs...)
	l.Emit(ctx, r)
}
