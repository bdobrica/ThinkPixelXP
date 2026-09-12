# ADR 0006: Optional scoped telemetry and explicit propagation boundaries

Status: Accepted

Date: 2026-09-12

## Decision

Add an opt-in Go telemetry adapter over the OpenTelemetry API, independent of
Decide, event submission, global provider configuration and exporter availability.
Applications explicitly annotate their execution spans and copy optional trace
correlation into unchanged semantic v1 evidence. Valid unsampled span contexts
still correlate. Traces never create assignments, exposures, workflow pins or
analysis units and never authorize execution.

Publish the separate telemetry-context 1.0.0 schema and XP-owned semantic
conventions. Use a bounded base64url JSON HTTP header for internal experiment
metadata alongside standard W3C trace context. Do not automatically put XP fields
in baggage. Internal injection/extraction is explicit and requires a scope from
independent authorization. Claimed metadata remains untrusted diagnostic data;
assignment and runtime-owned workflow claims still require their normal checks.

Provide a default-stripping external HTTP transport. Remove the XP header, all
baggage and tracestate from cloned requests and contexts on every request,
including redirects; retain ordinary traceparent. Broad stripping is deliberate:
internal information can otherwise travel in opaque baggage or vendor tracestate.
Applications own placement of this boundary, trusted transports and destination
authorization. This does not claim to intercept arbitrary application networking.

Keep assigned pipeline/variant attributes stable through fallback. Realized
treatment remains exposure evidence. Provide a scoped, bounded-projection lookup
from trace ID to distinct validated assignment facts, never a trace-based
population query. ClickHouse/UI drill-down and trace retention remain later work.

## Consequences

Existing semantic, assignment and ledger schema releases remain unchanged. Base
assignment SDKs remain standard-library-only. Go OTel API dependencies implement
span annotation and standard trace propagation; the SDK and official OTLP HTTP
exporter support recording/sampling and actual Collector interoperability tests.
No automatic instrumentation, payload capture, sampling policy, exporter or
global provider is installed by importing the adapter.

The local Collector is pinned, memory/batch bounded and exposed only on host
loopback. Its development debug exporter does not log span attributes or payloads
and is not durable trace storage. Only the disposable synthetic integration test
enables detailed output. Production authentication, TLS, redaction and a retained
trace backend remain explicit operator choices behind OTLP.
