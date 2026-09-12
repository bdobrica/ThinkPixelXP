# OpenTelemetry integration

The optional Go adapter is `thinkpixelxp/sdk/go/telemetry`. See the
[versioned contract](contracts/telemetry.md) for attributes, wire format and
authority boundaries. Python/Node assignment SDKs and the base Go decision path
are unchanged; other languages can implement the same opt-in context contract.

## Application wiring

Use your application's OpenTelemetry tracer/provider and exporter. Importing XP
does not install globals, start exporter goroutines, change sampling or publish
evidence. Given a retained `assignment.Assignment` and independently authorized
scope:

```go
metadata, err := telemetry.FromAssignment(scope, retained, "production", workflowID)
if err != nil {
    return err
}
ctx, err = telemetry.WithContext(ctx, metadata)
if err != nil {
    return err
}
ctx, span := tracer.Start(ctx, "pipeline.execute")
defer span.End()
telemetry.Annotate(ctx)

// At the actual exposure boundary, copy this optional value into your v1
// EventEnvelope.trace, with omitempty. Submit evidence regardless of sampling.
correlation := telemetry.Correlation(ctx)
_ = correlation
```

Use the same annotation on child execution spans that need explicit XP attributes;
OTel does not automatically inherit span attributes. Preserve original assignment
identity during fallback. A nil correlation is valid and does not excuse dropping
evidence. Assignment retention and outbox submission still have their existing
separate transaction boundary.

For an authorized internal hop, call `InjectInternal(ctx, request.Header, scope)`;
on its authenticated receiver use `ExtractInternal(ctx, request.Header, scope)`.
Do not derive `scope` from that header. The extracted data is diagnostic, not a
validated assignment or Run permission. Trace-only calls can use standard OTel
TraceContext. Keep internal clients destination-constrained and disable or
reauthorize redirects.

Use a dedicated client for third-party traffic:

```go
client := &http.Client{
    Transport: telemetry.ExternalTransport{Base: instrumentedTransport},
    Timeout: 30 * time.Second,
}
```

A nil Base uses `http.DefaultTransport`. Every outbound hop removes the XP header,
baggage and tracestate from both headers and context, retaining traceparent.
This is an application wiring requirement, not a global networking interceptor.
The wrapped transport must not reconstruct internal metadata independently.

## Local Collector

```sh
docker compose up -d otel-collector
make verify-otel
```

Compose pins `otel/opentelemetry-collector:0.145.0`, with OTLP/gRPC at
`127.0.0.1:4317` and OTLP/HTTP at `http://127.0.0.1:4318`. An application using an
OTLP HTTP exporter can set `OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318`.
The Collector uses a 128 MiB limiter, bounded batches and a 256 MiB container limit.
It is unauthenticated local development infrastructure; do not expose these ports
outside loopback or attach untrusted containers to its network.

The basic debug exporter with warning-level logs does not print individual spans,
attributes or payloads. **There is no retained trace backend or trace UI yet.**
Restarting the Collector loses buffered diagnostics; that must not lose XP evidence
from the independent ledger. Production requires operator-configured OTLP TLS,
authentication, redaction/capture policy and a retained exporter/backend. Do not
copy production payloads into debug logs.

`make verify-otel` validates the development configuration, starts its own
disposable container with detailed output, sends synthetic spans through the
official OTLP HTTP exporter, checks emitted XP attributes, and removes only that
container. `make verify` includes propagation/security, sampling, schema and
ledger drill-down tests but skips the live Collector unless its test URL is set.
See the recorded [verification evidence](evidence/telemetry-v1.md).

For local diagnostic lookup, load the scoped ledger projection and call
`ledger.TraceAssignments(projection, authorizedScope, traceID)`. This returns
distinct validated assignment facts; it is not an HTTP API, a finalized result,
or the later scalable ClickHouse query path.

Upstream references: [context propagation](https://opentelemetry.io/docs/concepts/context-propagation/),
[baggage security considerations](https://opentelemetry.io/docs/concepts/signals/baggage/),
[Collector configuration](https://opentelemetry.io/docs/collector/configuration/),
and the [pinned Collector release](https://github.com/open-telemetry/opentelemetry-collector-releases/releases/tag/v0.145.0).
