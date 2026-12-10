package telemetry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/exporters/stdout/stdoutlog"
	"go.opentelemetry.io/otel/exporters/stdout/stdouttrace"
	"go.opentelemetry.io/otel/log"
	sdklog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"
)

const (
	console = "console"
	otlp    = "otlp"
	none    = "none"
)

type Config struct {
	Service         string
	LogLevelSetting string
	LogLevel        string
	LogsExporter    string
	TracesExporter  string
	OTLPProtocols   map[string]string
	Stdout          io.Writer
}

type Providers struct {
	Logs   log.LoggerProvider
	Traces trace.TracerProvider
}

func Setup(ctx context.Context, cfg Config) (Providers, func(context.Context) error, error) {
	level, err := parseLevel(cfg.LogLevelSetting, cfg.LogLevel)
	if err != nil {
		return Providers{}, nil, err
	}
	logsExporters, err := parseExporters("OTEL_LOGS_EXPORTER", cfg.LogsExporter, console)
	if err != nil {
		return Providers{}, nil, err
	}
	tracesExporters, err := parseExporters("OTEL_TRACES_EXPORTER", cfg.TracesExporter, none)
	if err != nil {
		return Providers{}, nil, err
	}
	for setting, protocol := range cfg.OTLPProtocols {
		if protocol != "" && protocol != "http/protobuf" {
			return Providers{}, nil, fmt.Errorf("%s %q is not supported: use http/protobuf", setting, protocol)
		}
	}
	res, err := serviceResource(ctx, cfg.Service)
	if err != nil {
		return Providers{}, nil, err
	}
	logOptions := []sdklog.LoggerProviderOption{sdklog.WithResource(res)}
	for _, name := range logsExporters {
		processor, err := logProcessor(ctx, name, cfg.Stdout)
		if err != nil {
			return Providers{}, nil, err
		}
		logOptions = append(logOptions, sdklog.WithProcessor(minSeverity{processor, level}))
	}
	traceOptions := []sdktrace.TracerProviderOption{sdktrace.WithResource(res)}
	if len(tracesExporters) == 0 {
		traceOptions = append(traceOptions, sdktrace.WithSampler(sdktrace.NeverSample()))
	}
	for _, name := range tracesExporters {
		exporter, err := spanExporter(ctx, name, cfg.Stdout)
		if err != nil {
			return Providers{}, nil, err
		}
		traceOptions = append(traceOptions, sdktrace.WithBatcher(exporter))
	}
	logs, traces := sdklog.NewLoggerProvider(logOptions...), sdktrace.NewTracerProvider(traceOptions...)
	shutdown := func(ctx context.Context) error {
		return errors.Join(logs.Shutdown(ctx), traces.Shutdown(ctx))
	}
	return Providers{Logs: logs, Traces: traces}, shutdown, nil
}

func parseExporters(setting, value, fallback string) ([]string, error) {
	if value == "" {
		value = fallback
	}
	var names []string
	for name := range strings.SplitSeq(value, ",") {
		name = strings.ToLower(strings.TrimSpace(name))
		if !slices.Contains([]string{console, otlp, none}, name) {
			return nil, fmt.Errorf("%s %q is unknown: use console, otlp or none", setting, name)
		}
		if name != none && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, nil
}

func serviceResource(ctx context.Context, service string) (*resource.Resource, error) {
	res, err := resource.New(ctx, resource.WithTelemetrySDK(), resource.WithAttributes(semconv.ServiceName(service)), resource.WithFromEnv())
	if err != nil {
		return nil, fmt.Errorf("telemetry resource: %w", err)
	}
	return res, nil
}

func logProcessor(ctx context.Context, name string, stdout io.Writer) (sdklog.Processor, error) {
	if name == console {
		exporter, err := stdoutlog.New(stdoutlog.WithWriter(stdout))
		if err != nil {
			return nil, fmt.Errorf("console logs exporter: %w", err)
		}
		return sdklog.NewSimpleProcessor(exporter), nil
	}
	exporter, err := otlploghttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("OTLP logs exporter: %w", err)
	}
	return sdklog.NewBatchProcessor(exporter), nil
}

func spanExporter(ctx context.Context, name string, stdout io.Writer) (sdktrace.SpanExporter, error) {
	if name == console {
		return stdouttrace.New(stdouttrace.WithWriter(stdout))
	}
	exporter, err := otlptracehttp.New(ctx)
	if err != nil {
		return nil, fmt.Errorf("OTLP traces exporter: %w", err)
	}
	return exporter, nil
}
