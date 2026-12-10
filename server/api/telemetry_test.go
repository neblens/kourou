package api

import (
	"context"
	"net/http"
	"reflect"
	"testing"
	"uuid"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log/logtest"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
)

func identity(attrs []attribute.KeyValue) map[attribute.Key]string {
	found := map[attribute.Key]string{}
	for _, kv := range attrs {
		if kv.Key == "organisation" || kv.Key == "service_account" {
			found[kv.Key] = kv.Value.AsString()
		}
	}
	return found
}

func TestRequestTelemetryCarriesTheCallerIdentityOnlyOnceAuthenticated(t *testing.T) {
	org := newTenant(t)
	for _, tt := range []struct {
		name string
		key  string
		want map[attribute.Key]string
	}{
		{"authenticated", org.key, map[attribute.Key]string{"organisation": org.id, "service_account": org.serviceAccountID}},
		{"wrong key", "not-a-key", map[attribute.Key]string{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			logs, spans := logtest.NewRecorder(), tracetest.NewSpanRecorder()
			traces := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
			t.Cleanup(func() { _ = traces.Shutdown(context.Background()) })
			cfg := testConfig
			cfg.Logs, cfg.Traces = logs, traces
			server := newServerWith(t, cfg)

			call(t, http.MethodGet, server.URL+"/v1/models", tt.key, nil)

			var requests []map[attribute.Key]string
			for _, records := range logs.Result() {
				for _, r := range records {
					if r.Body.AsString() == "request" {
						requests = append(requests, identity(r.Attributes))
					}
				}
			}
			var traced []map[attribute.Key]string
			for _, span := range spans.Ended() {
				traced = append(traced, identity(span.Attributes()))
			}
			want := []map[attribute.Key]string{tt.want}
			if !reflect.DeepEqual(requests, want) || !reflect.DeepEqual(traced, want) {
				t.Fatalf("access records = %v, spans = %v, want %v", requests, traced, want)
			}
		})
	}
}

func TestRequestTelemetryNamesTheFullVersionedRoute(t *testing.T) {
	org := newTenant(t)
	logs, spans := logtest.NewRecorder(), tracetest.NewSpanRecorder()
	traces := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	t.Cleanup(func() { _ = traces.Shutdown(context.Background()) })
	cfg := testConfig
	cfg.Logs, cfg.Traces = logs, traces
	server := newServerWith(t, cfg)

	call(t, http.MethodGet, server.URL+"/v1/models/"+uuid.NewV7().String(), org.key, nil)

	var routes []string
	for _, records := range logs.Result() {
		for _, r := range records {
			for _, kv := range r.Attributes {
				if r.Body.AsString() == "request" && kv.Key == "route" {
					routes = append(routes, kv.Value.AsString())
				}
			}
		}
	}
	for _, span := range spans.Ended() {
		for _, kv := range span.Attributes() {
			if kv.Key == semconv.HTTPRouteKey {
				routes = append(routes, kv.Value.AsString())
			}
		}
	}
	if want := []string{"/v1/models/{model_id}", "/v1/models/{model_id}"}; !reflect.DeepEqual(routes, want) {
		t.Fatalf("logged and traced routes = %v, want %v", routes, want)
	}
}
