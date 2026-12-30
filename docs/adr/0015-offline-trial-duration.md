# ADR 0015: Runtime-measured offline trial duration

Status: Accepted

Date: 2026-12-30

## Decision

Extend [ADR 0012](0012-offline-runtime-adapter.md) and
[ADR 0013](0013-offline-repeated-trials.md) with an opt-in
[`1.3.0` offline run](../contracts/offline.md#timed-trial-receipts). The
runtime measures monotonic elapsed time from the start of pipeline execution
through its terminal outcome. Both completed and failed receipts carry the
duration, rounded up to whole milliseconds.

The deterministic latency evaluator compares that validated duration against
an inclusive threshold from the immutable evaluator configuration. The
threshold governs scoring and leaves execution deadlines and resource caps
with the existing runtime controls.

## Consequences

Operators select a timed run and a compatible runtime adapter. Existing
offline and replay contracts retain their receipt shapes. Evaluation evidence
retains its published format and pins the evaluator version. Timing runs with
recorded replay would require a compatible version that specifies both.
