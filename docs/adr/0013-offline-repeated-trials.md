# ADR 0013: Repeated trials from the published scenario count

Status: Accepted

Date: 2026-12-29

## Decision

Extend [ADR 0012](0012-offline-runtime-adapter.md) with an opt-in
[`1.1.0` offline run](../contracts/offline.md). A run reads the selected scenario's
published `trial_count` and dispatches a control and candidate trial for each
zero-based index in order. Each trial has a fresh correlation ID, deadline,
runtime environment, authorization decision and independent cap enforcement.
Every confirmed execution gets its own evaluation envelope. XP verifies execution
ID uniqueness across the comparison and stops dispatch on unconfirmed execution,
inconsistent receipts, or unconfirmed evidence delivery.

Repeated runs send `1.1.0` trial requests from index zero so an adapter that
validates only the original contract rejects the run before executing. The
`1.0.0` run and trial contracts retain one trial at index zero per arm. Terminal
receipts and standalone evaluation envelopes continue using `1.0.0`.

## Consequences

Existing run files and adapters retain their original semantics. Operators opt in
by selecting the new run version and using a compatible adapter. Scheduling
serially bounds in-flight work to one trial per comparison. The count applies to
each variant, so the operator's total cost and elapsed time can scale with twice
that count. Retry and reconciliation continue to operate on individual trial and
evidence identities. There is no snapshot or ledger migration.
