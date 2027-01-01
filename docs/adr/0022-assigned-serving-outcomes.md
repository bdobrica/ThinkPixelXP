# ADR 0022 — Serving outcomes from assigned runtime receipts

Status: Accepted

Extends [ADR 0021](0021-assigned-serving-latency.md).

## Decision

Collect explicit completion and failure outcomes from validated terminal
receipts in the existing protected stateless serving lane. Use the original
retained assignment, approved pipeline, and published iteration and snapshot.
Record a completed receipt after the serving gate admits its reply. Record a
failed receipt when the runtime reports failure and XP returns the normal
serving error. The breaker decision takes precedence. Receipt validation and
matching remain conditions for publication.

Use the same bounded publication path, scoped writer credential, and
append-only control-plane receipt store. Enable outcome collection through a
new opt-in receipt version. Count only explicitly reported outcomes in the
failure-rate denominator. Keep serving latency and cost aggregates defined
over completed executions.

## Consequences

The failure rate describes the retained outcomes of covered serving lanes.
The normal serving and breaker records remain the source for rejected or
aborted work. Terminal outcomes are operational diagnostics outside the
statistical evidence ledger. Earlier receipts preserve their measurement
coverage and outcome counts begin with explicit observations.

[Serving telemetry contract](../contracts/serving-latency.md)
