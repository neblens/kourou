package web

import (
	"context"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/propagation"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"

	"github.com/neblens/kourou/core/telemetry"
)

type Telemetry struct {
	Logs           log.LoggerProvider
	Traces         trace.TracerProvider
	TrustedProxies []netip.Prefix
	PublicEndpoint bool
}

type exchange struct {
	url     *url.URL
	start   time.Time
	caller  Caller
	failure error
}

type exchangeKey struct{}

const catchAll = "/"

func Observe(t Telemetry, next http.Handler) http.Handler {
	logger := t.Logs.Logger("github.com/neblens/kourou/server/common/web")
	options := []otelhttp.Option{otelhttp.WithTracerProvider(t.Traces), otelhttp.WithPropagators(propagation.TraceContext{})}
	if t.PublicEndpoint {
		options = append(options, otelhttp.WithPublicEndpointFn(func(*http.Request) bool { return true }))
	}
	traced := otelhttp.NewHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		x := r.Context().Value(exchangeKey{}).(*exchange)
		r.URL = x.url
		traceparent := propagation.MapCarrier{}
		propagation.TraceContext{}.Inject(r.Context(), traceparent)
		if value := traceparent.Get("traceparent"); value != "" {
			w.Header().Set("traceresponse", value)
		}
		out := &response{}
		next.ServeHTTP(out.track(w), r)
		if routeOf(r.Pattern) == catchAll {
			r.Pattern = ""
		}
		report(r, x, out, logger, clientAddr(r, t.TrustedProxies).String())
	}), "", options...)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == "/healthz" {
			next.ServeHTTP(w, r)
			return
		}
		x := &exchange{url: r.URL, start: time.Now()}
		observed := r.WithContext(context.WithValue(r.Context(), exchangeKey{}, x))
		if r.URL.RawQuery != "" {
			withoutQuery := *r.URL
			withoutQuery.RawQuery = ""
			observed.URL = &withoutQuery
		}
		traced.ServeHTTP(w, observed)
	})
}

func report(r *http.Request, x *exchange, out *response, logger log.Logger, ip string) {
	ctx := r.Context()
	identity := x.caller.attributes()
	spanAttrs := append([]attribute.KeyValue{semconv.ClientAddress(ip)}, identity...)
	request := []attribute.KeyValue{attribute.String("method", r.Method)}
	if route := routeOf(r.Pattern); route != "" {
		spanAttrs = append(spanAttrs, semconv.HTTPRouteKey.String(route))
		request = append(request, attribute.String("route", route))
	}
	span := trace.SpanFromContext(ctx)
	span.SetAttributes(spanAttrs...)
	if x.failure != nil {
		span.RecordError(x.failure)
		telemetry.Error(ctx, logger, "request failed", slices.Concat(request, []attribute.KeyValue{telemetry.ErrorAttr(x.failure)})...)
	}
	if out.failure != nil {
		telemetry.Warn(ctx, logger, "write response", telemetry.ErrorAttr(out.failure))
	}
	if !logger.Enabled(ctx, log.EnabledParameters{Severity: log.SeverityInfo}) {
		return
	}
	telemetry.Info(ctx, logger, "request", slices.Concat(request, []attribute.KeyValue{
		attribute.Int("status", out.status()),
		attribute.Int64("bytes", out.bytes),
		attribute.Int64("duration_ms", time.Since(x.start).Milliseconds()),
		attribute.String("ip", ip),
	}, identity)...)
}

func routeOf(pattern string) string {
	if i := strings.IndexByte(pattern, '/'); i >= 0 {
		return pattern[i:]
	}
	return pattern
}
