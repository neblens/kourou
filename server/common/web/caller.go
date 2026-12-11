package web

import (
	"context"

	"go.opentelemetry.io/otel/attribute"
)

type Caller struct {
	Organization   string
	ServiceAccount string
	ClientCert     string
}

func Identify(ctx context.Context, c Caller) {
	if x, ok := ctx.Value(exchangeKey{}).(*exchange); ok {
		x.caller = c
	}
}

func (c Caller) attributes() []attribute.KeyValue {
	var attrs []attribute.KeyValue
	for _, field := range []struct{ key, value string }{
		{"organization", c.Organization},
		{"service_account", c.ServiceAccount},
		{"client_cert", c.ClientCert},
	} {
		if field.value != "" {
			attrs = append(attrs, attribute.String(field.key, field.value))
		}
	}
	return attrs
}
