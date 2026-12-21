package telemetry

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
)

func Info(ctx context.Context, l any, msg string, attrs ...attribute.KeyValue) {}
