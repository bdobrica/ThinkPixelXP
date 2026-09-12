# OpenTelemetry v1 verification evidence

Date: 2026-09-12. Environment: Go 1.26.0 linux/amd64; repository Python virtual
environment and independent Node.js assignment conformance runner; local Docker.

Implemented surface: [ADR 0006](../adr/0006-opentelemetry.md),
[telemetry contract](../contracts/telemetry.md), and [integration guide](../telemetry.md).

## Checks performed

- `go test -race ./sdk/go/telemetry ./ledger`: passed. Covers all requested span
  attributes and their types, purpose/workflow handling, valid sampled and
  unsampled correlation, missing traces, schema fixture reader/writer compatibility,
  exact release dispatch, malformed/duplicate/oversized context rejection,
  non-canonical base64 rejection and independent scope agreement.
- HTTP boundary tests: passed. XP header, baggage and tracestate are removed
  case-insensitively from cloned requests and their contexts; nested standard
  instrumentation cannot restore stripped values; traceparent survives; redirects
  remain stripped; caller-owned request/context values remain unchanged.
- Ledger drill-down tests: passed. Actual OTel-generated trace/span IDs on twenty
  fallback exposures resolve through reconciled evidence to one original assignment
  and one weight-one unit, with or without sampling. Delayed untraced outcomes
  remain attached. One trace can also resolve multiple assignments without merging
  their subjects; repeated assignment facts deduplicate. Invalid links, missing
  traces and cross-scope queries cannot fabricate matches.
- `make verify PYTHON=.venv/bin/python`: passed, including 25 Python tests,
  historical schemas, independent Go/Python/Node assignment vectors, all Go race
  tests, `go vet ./...`, and formatting checks. Live-service tests are separately
  gated rather than claimed from their ordinary skipped run.
- `make verify-otel`: passed against `otel/opentelemetry-collector:0.145.0`.
  Validated the development configuration, exported a synthetic span using the
  official Go OTLP HTTP exporter, and confirmed XP assignment, iteration and
  workflow attributes traversed the real Collector batch/export pipeline. Detailed
  output was enabled only in the disposable test container, which was stopped.
- `make verify-ledger`: passed against disposable PostgreSQL 16.13 and NATS 2.14.6,
  exercising published registry → JetStream → raw inbox → reconciled projection.
- `docker compose config --quiet`, `bash -n scripts/test_otel.sh`, and
  `git diff --check`: passed. Reviewed the change for unrelated edits, historical
  schema drift and sensitive payloads; fixtures contain synthetic opaque IDs only.

## Limits

This is an opt-in primary Go adapter and language-neutral wire contract, not
automatic application instrumentation or a Python/Node telemetry SDK. Applications
must wire authorized internal hops, external HTTP clients and equivalent non-HTTP
boundaries. The test does not qualify a live ThinkPixelAR/MEM/LLMGW deployment.

The Collector development pipeline is not retained trace storage and does not
publish XP evidence to NATS. Production TLS/authentication, redaction and backend
retention were not deployed or tested. Lookup scans the existing bounded ledger
projection; scalable ClickHouse queries, a trace UI and decision-grade statistics
remain pending. Telemetry failures and sampling never replace durable evidence or
Run authorization.
