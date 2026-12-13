# 0005. Logs and traces go through OpenTelemetry in every process

## Status

Accepted.

## Context

- Big accounts require OpenTelemetry, so their collectors must receive Kourou's logs and traces without a translation layer.
- Logging through one API and exporting through another would leave two pipelines to configure and correlate.
- An install must still need nothing beyond its database, its storage and its keys.

## Decision

- OpenTelemetry is the logging and tracing API in every Kourou process, `core` included, and `log/slog` is not used.
- `core/telemetry` holds the emit helpers, and `server/common/telemetry` sets up the SDK, the exporters and the providers.
- Providers are injected through each component's config, never read from OpenTelemetry globals.
- Export is OTLP over HTTP only: `OTEL_EXPORTER_OTLP_PROTOCOL` and its `_LOGS_` and `_TRACES_` variants accept empty or `http/protobuf`, and `grpc` fails at startup.
- `OTEL_LOGS_EXPORTER` defaults to `console`, JSON records on standard output, so an install needs no collector, and `OTEL_TRACES_EXPORTER` defaults to `none`.
- The middleware strips the query string before `otelhttp` sees the request, since `otelhttp` records `url.query` and a query can carry a signed link.
- Rejected: `log/slog` bridged to OpenTelemetry, so the code calls one telemetry API only.

## Consequences

- `core` and `client` now depend on the OpenTelemetry API modules, the only dependencies `core` takes beyond the stdlib.
- gRPC is linked transitively by the trace exporter, though never used or configurable.
- Every log and span a process emits passes through the helpers, which never take a query string, a credential, a body or a subscription URL or secret.
- An operator points an existing collector at Kourou with the standard `OTEL_*` variables, see [configuration](https://kourou.neblens.com/operate/guides/custom-deployment/configuration/).
