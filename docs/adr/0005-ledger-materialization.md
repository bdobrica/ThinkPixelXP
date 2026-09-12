# ADR 0005: Reconciled facts and reproducible analysis-unit projections

Status: Accepted

Date: 2026-09-12

## Decision

Build ledger validation and materialization over a consistent snapshot of the
retained raw inbox from ADR 0004. Raw envelopes and their first ingestion times
remain immutable evidence. Persist fact classifications, correlations, retained
reference documents/artifacts, and analysis-unit rows as an atomic, versioned,
rebuildable projection. A lost or failed projection never acknowledges or deletes
raw evidence. Reconciliation runs independently of serving and raw ingestion.

Resolve XP-published definitions and exact decision snapshots through a registry
port. Resolve runtime-owned WorkflowInstance records through a separate adapter;
XP does not invent workflow pins or take ownership of runtime execution. Check
workflow creation identity and append-only pins against retained observations.
Resolve artifacts with scoped digest verification and prohibit network schema refs.
Missing references remain pending; invalid evidence is classified with stable
reason codes. Backend errors leave the previous projection intact. Retained
immutable reference copies can support offline reconciliation but do not authorize
new references or override registry publication.

Aggregate only validated production assignments, once per scoped experiment
iteration and randomized subject, preserving the originally assigned variant.
Repeated events for one assignment have one assignment effect. Distinct assignment
IDs for one iteration/subject are an identity ambiguity, not extra samples: expose
the affected facts as rejected and withhold that unit until the underlying evidence
is resolved. Conflicting workflow pin claims are handled likewise. These derived
classifications may change when late evidence arrives; original facts never do.

Keep exposures, fallbacks, optional traces and delayed outcomes attached to the
original assignment. Evaluation target pipelines resolve independently of intended
assignment pipelines, allowing measurement of fallback execution without rewriting
ITT. Purpose and workflow agreement still apply. Standalone evaluation facts are
retained without creating production subjects.

Implement half-open assignment-relative windows and exact event-time ordering,
including fractional seconds beyond nanoseconds. Sum/mean use exact rational
arithmetic; export continuous aggregates as numerator/denominator decimal strings
so non-terminating means and large values are not silently rounded. Missing values
are explicit; no exposure or trace is required to retain an assigned subject.
Feedback/evaluation conversion is an opt-in versioned source-mapping artifact,
initially typed identity or scalar equality, not an implicit coercion or metric DSL.

## Consequences

The initial adapter reuses bbolt, with a bounded full-scope rebuild and atomic
replacement of the derived generation. It favors correctness and deterministic
replay; it is not the scalable ClickHouse materializer, a finalized statistical
result, or an automatic assignment/outbox emitter. Registry reads use XP's public
service port, not another component's database. No new dependency is needed.

Existing semantic, assignment and transport wire releases remain unchanged.
Separate ledger projection and source-mapping schemas define the new opt-in
integration surface. Later incremental/ClickHouse adapters must preserve the same
deduplication, reference checks, event-time semantics and unit weight.
