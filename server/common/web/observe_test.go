package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/log/logtest"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"
)

type observed struct {
	handler http.Handler
	logs    *logtest.Recorder
	spans   *tracetest.SpanRecorder
}

func observe(t *testing.T, routes *http.ServeMux) observed {
	t.Helper()
	logs, spans := logtest.NewRecorder(), tracetest.NewSpanRecorder()
	traces := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	t.Cleanup(func() { _ = traces.Shutdown(context.Background()) })
	return observed{Observe(Telemetry{Logs: logs, Traces: traces, PublicEndpoint: true}, routes), logs, spans}
}

func (o observed) serve(req *http.Request) *httptest.ResponseRecorder {
	res := httptest.NewRecorder()
	o.handler.ServeHTTP(res, req)
	return res
}

func (o observed) records() []logtest.Record {
	var all []logtest.Record
	for _, records := range o.logs.Result() {
		all = append(all, records...)
	}
	return all
}

func fileRoutes() *http.ServeMux {
	routes := http.NewServeMux()
	routes.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	routes.HandleFunc("GET /models/{model_id}/file", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("model"))
	})
	return routes
}

func TestAccessRecordCarriesTheRequestOutcomeAndItsTraceID(t *testing.T) {
	for _, tt := range []struct {
		name, remoteAddr, forwardedFor, ip string
	}{
		{"IPv4 client", "192.0.2.1:1234", "", "192.0.2.1"},
		{"IPv6 client", "[2001:db8::1]:1234", "", "2001:db8::1"},
		{"untrusted peer forging its address", "192.0.2.1:1234", "198.51.100.7", "192.0.2.1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			o := observe(t, fileRoutes())
			req := httptest.NewRequest(http.MethodGet, "/models/m1/file", nil)
			req.RemoteAddr = tt.remoteAddr
			if tt.forwardedFor != "" {
				req.Header.Set("X-Forwarded-For", tt.forwardedFor)
			}

			o.serve(req)

			records, spans := o.records(), o.spans.Ended()
			if len(records) != 1 || len(spans) != 1 {
				t.Fatalf("records = %d, spans = %d, want one of each", len(records), len(spans))
			}
			var attrs []attribute.KeyValue
			for _, kv := range records[0].Attributes {
				if kv.Key != "duration_ms" {
					attrs = append(attrs, kv)
				}
			}
			want := []attribute.KeyValue{
				attribute.String("method", http.MethodGet),
				attribute.String("route", "/models/{model_id}/file"),
				attribute.Int("status", http.StatusCreated),
				attribute.Int64("bytes", 5),
				attribute.String("ip", tt.ip),
			}
			if body := records[0].Body.AsString(); body != "request" || !reflect.DeepEqual(attrs, want) {
				t.Fatalf("record = %q %v, want %q %v", body, attrs, "request", want)
			}
			if got, want := trace.SpanContextFromContext(records[0].Context).TraceID(), spans[0].SpanContext().TraceID(); got != want {
				t.Fatalf("record trace ID = %s, want the span's %s", got, want)
			}
			var clientAddress []string
			for _, kv := range spans[0].Attributes() {
				if kv.Key == semconv.ClientAddressKey {
					clientAddress = append(clientAddress, kv.Value.AsString())
				}
			}
			if !reflect.DeepEqual(clientAddress, []string{tt.ip}) {
				t.Fatalf("span client.address = %v, want [%s]", clientAddress, tt.ip)
			}
		})
	}
}

func TestHealthCheckIsNeitherTracedNorLogged(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			o := observe(t, fileRoutes())

			o.serve(httptest.NewRequest(method, "/healthz", nil))

			if records, spans := o.records(), o.spans.Ended(); len(records) != 0 || len(spans) != 0 {
				t.Fatalf("records = %d, spans = %d, want none", len(records), len(spans))
			}
		})
	}
}

func TestRequestRefusedBeforeRoutingCarriesNoRoute(t *testing.T) {
	routes := http.NewServeMux()
	routes.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) })
	o := observe(t, routes)

	o.serve(httptest.NewRequest(http.MethodGet, "/models/m1/file", nil))

	records, spans := o.records(), o.spans.Ended()
	if len(records) != 1 || len(spans) != 1 {
		t.Fatalf("records = %d, spans = %d, want one of each", len(records), len(spans))
	}
	for _, kv := range records[0].Attributes {
		if kv.Key == "route" {
			t.Fatalf("record route = %s, want none", kv.Value.AsString())
		}
	}
	for _, kv := range spans[0].Attributes() {
		if kv.Key == semconv.HTTPRouteKey {
			t.Fatalf("span http.route = %s, want none", kv.Value.AsString())
		}
	}
	if name := spans[0].Name(); name != http.MethodGet {
		t.Fatalf("span name = %q, want %q", name, http.MethodGet)
	}
}

func TestTraceresponseHeaderCarriesTheRequestTraceID(t *testing.T) {
	o := observe(t, fileRoutes())

	res := o.serve(httptest.NewRequest(http.MethodGet, "/models/m1/file", nil))

	carrier := propagation.MapCarrier{"traceparent": res.Header().Get("traceresponse")}
	got := trace.SpanContextFromContext(propagation.TraceContext{}.Extract(context.Background(), carrier))
	if want := o.span(t).SpanContext(); !got.WithRemote(false).Equal(want) {
		t.Fatalf("traceresponse = %q, want the span context %v", carrier.Get("traceparent"), want)
	}
}

func TestSignedLinkLeavesNoSignatureInTelemetry(t *testing.T) {
	var seen string
	routes := http.NewServeMux()
	routes.HandleFunc("GET /models/{model_id}/file", func(_ http.ResponseWriter, r *http.Request) {
		seen = r.URL.Query().Get("signature")
	})
	o := observe(t, routes)

	o.serve(httptest.NewRequest(http.MethodGet, "/models/m1/file?expires=1700000000&signature=s3cr3t", nil))

	if seen != "s3cr3t" {
		t.Fatalf("handler saw signature %q, want the one sent", seen)
	}
	var exported []string
	for _, kv := range o.span(t).Attributes() {
		exported = append(exported, kv.Value.String())
	}
	for _, r := range o.records() {
		for _, kv := range r.Attributes {
			exported = append(exported, kv.Value.String())
		}
	}
	for _, value := range exported {
		if strings.Contains(value, "s3cr3t") || strings.Contains(value, "signature") {
			t.Fatalf("exported %q, want no signature", value)
		}
	}
}

func TestIncomingTraceparentIsNotTheParentOnAPublicEndpoint(t *testing.T) {
	o := observe(t, fileRoutes())
	req := httptest.NewRequest(http.MethodGet, "/models/m1/file", nil)
	req.Header.Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")

	o.serve(req)

	span := o.span(t)
	if span.Parent().IsValid() || span.SpanContext().TraceID().String() == "0af7651916cd43dd8448eb211c80319c" {
		t.Fatalf("parent = %v, trace ID = %s, want a new root", span.Parent(), span.SpanContext().TraceID())
	}
}

type brokenConnection struct {
	*httptest.ResponseRecorder
}

func (brokenConnection) Write([]byte) (int, error) {
	return 0, errors.New("connection reset")
}

func TestFailedResponseWriteIsLoggedWithTheRequestTrace(t *testing.T) {
	o := observe(t, fileRoutes())

	o.handler.ServeHTTP(brokenConnection{httptest.NewRecorder()}, httptest.NewRequest(http.MethodGet, "/models/m1/file", nil))

	var failures []logtest.Record
	for _, r := range o.records() {
		if r.Body.AsString() == "write response" {
			failures = append(failures, r)
		}
	}
	if len(failures) != 1 || failures[0].Severity != log.SeverityWarn || !reflect.DeepEqual(failures[0].Attributes, []attribute.KeyValue{attribute.String("error", "connection reset")}) {
		t.Fatalf("write response records = %v, want one warning with the write error", failures)
	}
	if got, want := trace.SpanContextFromContext(failures[0].Context).TraceID(), o.span(t).SpanContext().TraceID(); got != want {
		t.Fatalf("record trace ID = %s, want the span's %s", got, want)
	}
}

func TestHandlerCanStillSetAWriteDeadline(t *testing.T) {
	routes := http.NewServeMux()
	routes.HandleFunc("GET /models/{model_id}/file", func(w http.ResponseWriter, _ *http.Request) {
		if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Minute)); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
		}
	})
	server := httptest.NewServer(observe(t, routes).handler)
	t.Cleanup(server.Close)

	res, err := http.Get(server.URL + "/models/m1/file")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()

	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", res.StatusCode, http.StatusOK)
	}
}

func (o observed) span(t *testing.T) sdktrace.ReadOnlySpan {
	t.Helper()
	spans := o.spans.Ended()
	if len(spans) != 1 {
		t.Fatalf("spans = %d, want one", len(spans))
	}
	return spans[0]
}
