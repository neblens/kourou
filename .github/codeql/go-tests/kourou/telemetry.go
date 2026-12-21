package kourou

import (
	"context"
	"net/http"

	"go.opentelemetry.io/otel/attribute"

	"github.com/neblens/kourou/core/telemetry"
	"github.com/neblens/kourou/server/common/links"
)

func record(ctx context.Context, r *http.Request, s links.Signer) []attribute.KeyValue {
	telemetry.Info(ctx, nil, "request "+r.URL.String()) // BAD
	return []attribute.KeyValue{
		attribute.String("query", r.URL.RawQuery),                   // BAD
		attribute.String("signature", r.URL.Query().Get("sig")),     // BAD
		attribute.String("auth", r.Header.Get("Authorization")),     // BAD
		attribute.String("link", s.URL("https://kourou.test/", "")), // BAD
		attribute.String("path", r.URL.Path),                        // GOOD
		attribute.String("agent", r.Header.Get("User-Agent")),       // GOOD
	}
}
