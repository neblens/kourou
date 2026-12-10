package telemetry

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/neblens/kourou/core/telemetry"
)

func setup(t *testing.T, cfg Config) (Providers, *bytes.Buffer, func()) {
	t.Helper()
	stdout := &bytes.Buffer{}
	cfg.Service, cfg.Stdout = "kourou-test", stdout
	providers, shutdown, err := Setup(context.Background(), cfg)
	if err != nil {
		t.Fatalf("setup = %v", err)
	}
	return providers, stdout, func() {
		if err := shutdown(context.Background()); err != nil {
			t.Fatalf("shutdown = %v", err)
		}
	}
}

func TestSetupRefusesAnUnknownSetting(t *testing.T) {
	for _, tt := range []struct {
		name string
		cfg  Config
		want string
	}{
		{"unknown logs exporter", Config{LogsExporter: "console,syslog"}, "OTEL_LOGS_EXPORTER"},
		{"unknown traces exporter", Config{TracesExporter: "jaeger"}, "OTEL_TRACES_EXPORTER"},
		{"unknown log level", Config{LogLevelSetting: "ADMIN_LOG_LEVEL", LogLevel: "verbose"}, "ADMIN_LOG_LEVEL"},
		{"OTLP over gRPC", Config{LogsExporter: "otlp", OTLPProtocols: map[string]string{"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL": "grpc"}}, "OTEL_EXPORTER_OTLP_LOGS_PROTOCOL"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, _, err := Setup(context.Background(), tt.cfg); err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("setup = %v, want an error naming %s", err, tt.want)
			}
		})
	}
}

func TestRecordBelowTheLogLevelIsNotExported(t *testing.T) {
	providers, stdout, shutdown := setup(t, Config{LogLevel: "WARN", LogsExporter: "Console"})
	defer shutdown()
	logger := providers.Logs.Logger("test")

	telemetry.Info(context.Background(), logger, "below the level")
	telemetry.Warn(context.Background(), logger, "at the level")

	if got := stdout.String(); strings.Contains(got, "below the level") || !strings.Contains(got, "at the level") {
		t.Fatalf("stdout = %s, want only the warning", got)
	}
}

func TestEnvironmentCannotRenameTheService(t *testing.T) {
	t.Setenv("OTEL_SERVICE_NAME", "shared")
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.name=shared,deployment.environment=dev")
	providers, stdout, shutdown := setup(t, Config{LogsExporter: "console"})

	telemetry.Info(context.Background(), providers.Logs.Logger("test"), "named")
	shutdown()

	if got := stdout.String(); !strings.Contains(got, `"service.name":"kourou-test"`) || !strings.Contains(got, `"deployment.environment":"dev"`) {
		t.Fatalf("stdout = %s, want service.name kourou-test and the environment's other attributes", got)
	}
}

func TestOTLPAndConsoleBothReceiveEachRecord(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
	}))
	t.Cleanup(collector.Close)
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", collector.URL)
	providers, stdout, shutdown := setup(t, Config{LogsExporter: "otlp,console"})

	telemetry.Info(context.Background(), providers.Logs.Logger("test"), "to both")
	shutdown()

	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 1 || paths[0] != "/v1/logs" || !strings.Contains(stdout.String(), "to both") {
		t.Fatalf("collector paths = %v, stdout = %s, want the record at /v1/logs and on stdout", paths, stdout)
	}
}

func TestNoExporterPrintsNothingYetIssuesTraceIDs(t *testing.T) {
	providers, stdout, shutdown := setup(t, Config{LogsExporter: "none", TracesExporter: "none"})

	_, span := providers.Traces.Tracer("test").Start(context.Background(), "request")
	telemetry.Info(context.Background(), providers.Logs.Logger("test"), "silent")
	span.End()
	shutdown()

	if !span.SpanContext().TraceID().IsValid() || stdout.Len() != 0 {
		t.Fatalf("trace ID = %s, stdout = %s, want a trace ID and no output", span.SpanContext().TraceID(), stdout)
	}
}
