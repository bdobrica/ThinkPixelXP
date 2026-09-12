# Ledger and materialization v1

[ADR 0005](../adr/0005-ledger-materialization.md) specifies the implementation
boundary. The original [semantic contracts](semantics.md) remain authoritative.
This document defines the new opt-in
[projection schema](../../contracts/ledger/v1/projection.schema.json) and
[source-mapping artifact](../../contracts/ledger/v1/source-mapping.schema.json).
MUST/MUST NOT requirements below are intentionally normative.

## Evidence versus derived generations

The retained inbox contains immutable Assignment, Exposure, Outcome, Feedback and
Evaluation envelopes and their first `received_at` times. It remains the replay
source. The ledger reads a consistent, bounded inbox snapshot and atomically
persists a complete derived generation containing:

- fact classifications and the original envelope JSON values;
- explicit assignment, experiment/iteration, subject and assigned-variant joins;
- analysis-unit rows and measurement provenance;
- retained scoped reference documents and verified measurement artifact bytes.

Fact envelopes retain trace/span, workflow, execution IDs, assigned and realized
treatment, evaluator provenance, producer event time and protocol deviations.
Original byte-for-byte envelopes remain in the raw inbox; JSON serialization of a
projection may normalize insignificant whitespace. Receipt time never replaces
producer event time. Delayed evidence does not require a live trace or execution.

Projection revisions increase only when the complete generation changes. A source
digest binds event-ID-ordered raw envelopes and their receipt metadata; reference
resolution can change a generation without changing this source digest. The
retained references record the inputs to that change. Commit uses an expected
revision check, so a stale writer cannot replace a newer generation. Failure,
cancellation or capacity exhaustion leaves the previous generation intact.

The projection is derived, not another authority: it cannot amend raw events,
change registry publication, redefine assignment, or grant Run authority. Raw
ingestion/ACK and reconciliation are separate stages. A committed raw fact can be
ACKed while its ledger classification is pending or before a projector runs.

## Validation states and reference agreement

| State | Meaning | Materialization |
| --- | --- | --- |
| `valid` | Required references and fact-specific invariants agree | Eligible for its configured source/purpose, not automatically decision-grade |
| `pending` | An assignment, publication, workflow pin or required artifact is missing | Retained and retried, never fabricated |
| `rejected` | Resolved evidence conflicts with identity or measurement semantics | Retained with a stable reason code, not used as a value |

Resolver/backend errors are not evidence against a subject: they fail the pass
instead of reclassifying facts. Cached copies of previously verified immutable
publications support offline replay; they do not publish or authorize new IDs.
Unknown or malformed source-mapping formats leave a measurement pending, allowing
another explicitly supported mapping adapter/release rather than implicit coercion.

Assignments MUST agree with the iteration's randomization unit, variant and
pipeline, its configured metric units, and the exact historical decision snapshot.
Snapshot comparison uses variant identity/allocation/pipeline and eligibility
digest/media type, not variant array order, display labels or locator hints.
Published reference responses MUST match the requested scope, ID and version.

Repeated assignment envelopes for the same assignment ID have one assignment
effect. Different content/purpose for one assignment ID is rejected. Distinct
assignment IDs claiming one iteration/subject/purpose are an ambiguous retained
identity, not extra independent samples. All such otherwise valid claims are
classified `unit_assignment_conflict`; no arbitrary arrival-order winner or
analysis row is produced for that unit. Consumers MUST surface this withheld
population as invalid evidence, not silently treat it as ordinary missing data.

Workflow-scoped evidence MUST carry the original workflow/subject ID. Whenever
a workflow ID is supplied, a runtime-owned WorkflowInstance must resolve; its
pin for the experiment must equal the retained assignment payload. A not-yet-added
pin is pending, a different pin is rejected. Observed workflow creation identity
and existing pins cannot be removed or changed across refreshes. XP reads this
public wire record through an adapter; it does not create runtime workflows/pins.

Exposure, outcome and feedback purpose MUST agree with their assignment.
Evaluations always have envelope purpose `evaluation`; their target purpose must
agree with any referenced assignment. Conflicting purpose/workflow descriptions
of one execution ID are rejected. Evaluation target pipelines resolve independently
of the assigned intended pipeline: a fallback can be evaluated without moving the
subject to another ITT group. Standalone evaluations remain valid facts without
creating production assignments or analysis units.

Outcome values MUST match the resolved metric's binary/continuous type and analysis
unit. Only exact configured metric versions enter a unit's measurements; other
valid published diagnostic metric facts are retained but not silently substituted.
Completed evaluation scores MUST validate against the digest-verified evaluator
output schema. Network schema references are prohibited. Failed/replay-diverged
evaluations have no score and never become implicit numeric zero. Conflicting
evaluation IDs are rejected; identical evaluation payload/time/workflow claims
in multiple event envelopes have one measurement effect.

## One row per randomized subject

Only valid production assignments create primary online rows. The identity is
scope + experiment ID + iteration + configured subject unit/ID; the row retains
its assignment ID, assigned variant and assignment time. Weight is always **1**.
Traces, spans, requests and exposures cannot create additional randomized units.
Repeated legitimate outcome observations are aggregated according to the configured
metric, not turned into independently weighted subjects.

Missing exposure, fallback, failed execution, or absent outcomes does not remove
an otherwise valid assigned subject. Exposure and protocol-deviation event IDs
are separate row provenance; realized components never overwrite the assigned
variant. Each primary/guardrail metric appears once per row at its published version.

Windows are `[assigned_at, assigned_at + window_seconds)`. Times are compared as
exact UTC seconds plus rational fractional seconds, without truncation at nanosecond
precision or a `time.Duration` window limit. Ingestion/arrival order is irrelevant.
`last` sorts by event time then lexical event ID. `any` performs boolean OR;
`sum` and `mean` use exact numeric arithmetic. Continuous results are encoded as
reduced `{numerator, denominator}` decimal strings, with a positive denominator;
for example a mean of one third is `{ "numerator": "1", "denominator": "3" }`.
Consumers must explicitly choose display/estimator rounding, never parse through
binary floating point merely to preserve storage compatibility.

Measurement states distinguish `observed`, `zero` (explicit empty-window policy),
`missing`, `pending`, and `invalid`. Pending or rejected relevant facts inside a
window block the measurement rather than silently yielding false/zero. Facts
outside the window remain retained but do not enter its value. Empty windows
follow the immutable metric's missing-value policy; event IDs remain empty, so
absence of feedback is distinguishable from an observed negative report.
Feedback response-rate reporting and experiment health remain the statistics work.

Measurements retain all contributing event IDs in event-time order. Failed
evaluations contribute no score observation. A later valid in-window outcome
revises the derived generation, not its source facts. These are provisional rows:
finalization/watermarks, SRM, estimator confidence and decision-grade reporting
remain separate pending work.

## Explicit source mapping

Outcome metrics already contain typed values. Feedback and evaluation metrics
require their published `source_configuration` digest to resolve to an explicitly
supported mapping. Version 1.0.0 supports:

```json
{"schema_version":"1.0.0","input_kind":"number","operation":"identity"}
```

```json
{"schema_version":"1.0.0","input_kind":"number","operation":"equals","equals":1}
```

`identity` requires matching input and metric output types: boolean → binary,
number → continuous. `equals` compares a scalar of the declared input kind exactly
and produces a binary result (for example thumbs-up equals 1). It is not truthiness.
Evaluation uses `payload.score`; feedback uses `payload.value`; source keys and
evaluator versions still come from the published metric. No arbitrary expressions,
code execution, external requests or reinterpretation of unsupported artifacts
are introduced. A mapping change requires a new metric version under v1 semantics.

## Compatibility and resource limits

Semantic, snapshot and transport releases are unchanged. The source mapping and
projection each have independent `1.0.0` schema identities; old readers must opt
in. Retained raw inboxes require no migration. Enable a separate new projection
file; never repurpose the inbox as a projection database. No PostgreSQL evidence
tables or cross-component database joins are introduced.

The initial reference implementation uses full-scope reconciliation, defaulting to
10,000 raw facts and 64 MiB of serialized input/projection. Each reference/artifact
is limited to 1 MiB. Over-limit passes fail instead of silently truncating a
population. One process owns each bbolt file; durable volumes and filesystem
headroom remain operator responsibilities. This is a bounded correctness adapter,
not a production-throughput qualification or the pending incremental ClickHouse
materializer. Replacement adapters MUST preserve these validation, deduplication,
provenance and sample-weight semantics.
