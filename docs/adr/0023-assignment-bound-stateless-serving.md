# ADR 0023 — Serving receipts from an assigned stateless lane

Status: Accepted

Extends [ADR 0021](0021-assigned-serving-latency.md) and
[ADR 0022](0022-assigned-serving-outcomes.md).

## Decision

An opt-in `xp-shadow` stateless lane can publish existing serving receipts when
it owns runtime dispatch and the original local assignment. Authenticate one
serving credential for one operator-approved subject. Use the same scoped
published snapshot, hashed eligibility artifact, and durable assignment checks
as the protected lane. Require the exact experiment, version, variant, and
registered pipeline before dispatch. The caller supplies only the ordinary
turn input. The original assignment remains the attribution source.

The lane uses the normal stateless runtime Turn and validates the terminal
receipt before publishing through the existing scoped writer. It refuses
pipelines with a JSON guardrail artifact. Operators use the protected owner
for pipelines pinned to a breaker policy. Runtime authorization, execution
caps and measurement stay with the runtime. Neither assignment nor receipt
publication grants Run authority or creates semantic exposure evidence.

## Consequences

The existing receipt, runtime, registry and assignment wire releases and the
protected breaker workflow retain their contracts. The new lane runs the same
production serving endpoint. It covers stateless subject bindings and one
published variant per configuration. Sessions, arbitrary request attribution,
and a generic receipt-ingestion credential stay outside this integration.
