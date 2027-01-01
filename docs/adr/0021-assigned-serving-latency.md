# ADR 0021 — Serving latency from assigned runtime receipts

Status: Accepted

## Decision

Collect serving duration from validated terminal receipts at the XP serving
boundary. Begin with the existing protected stateless production lane, where XP
owns the local assignment decision and runtime dispatch. Join each completed
receipt that passed the final serving gate to the retained original assignment.
Use runtime-measured duration and the exact published snapshot, iteration, arm,
and pipeline identities. Preserve the existing runtime and assignment releases.

The lane may publish a minimal operational receipt to the scoped control plane
with a dedicated write-only credential. Make publication bounded and independent
of returning the serving reply. XP verifies the published references, retains
receipts by scoped execution ID in its own PostgreSQL store, and serves aggregate
counts and mean duration through the authorized iteration view. An identical
retry leaves the receipt unchanged. Reuse of an execution ID with different
content is a conflict.

## Consequences

The runtime remains responsible for authorization and measurement. Coverage
depends on receipt collection and delivery. A count describes recorded
executions and does not attest statistical sample size, evidence closure, or
serving health. The diagnostic store is outside the semantic ledger and the
ClickHouse generation described in [ADR 0007](0007-clickhouse-analytics.md).
This initial adapter does not provide generic runtime ingestion, durable
delivery retries, or automatic receipt retention.

[Serving latency contract](../contracts/serving-latency.md)
