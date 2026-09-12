# ADR 0008: Fixed-horizon statistics with separate evidence health

Status: Accepted

Date: 2026-09-12

## Decision

Analyze the published primary metric of one two-arm ExperimentVersion using one
committed, scoped ledger projection with its retained immutable references. Select
production assignments in a preregistered enrollment window and give each randomized
subject weight one. Preserve original assignment through fallback; exposure,
requests and spans cannot enroll subjects or increase statistical weight. SRM uses
assigned subjects, not subjects with an observed outcome. Published allocation
weights determine the expected ratio.

Introduce separately versioned analysis-plan and analysis-result contracts without
changing historical semantic, assignment or ledger releases. A plan pins scope,
experiment version, control/candidate order, registration time, enrollment bounds,
analysis time, minimum usable subjects per arm and SRM threshold. Enrollment is
start-inclusive/end-exclusive. Analysis time cannot precede enrollment end plus
the immutable metric window. These are fixed-horizon intervals, not a sequential
test; inspecting previews does not permit significance-based early stopping.

Report candidate-minus-control absolute difference. Use Newcombe's combination of
Wilson intervals for binary probabilities and Welch's unequal-variance t interval
for continuous means, both at 95% confidence. Aggregate exact ledger rationals
before floating-point interval calculation. Unsupported numerical range and zero
continuous variance yield an explicit unavailable interval, never NaN, infinity or
a fabricated zero-width interval. The default minimum is 100 usable units per arm,
configurable before enrollment with a floor of 30; this is not a power guarantee.

Use Pearson's two-arm chi-square SRM test with one degree of freedom, default
alpha 0.0005 and a preregistered configurable threshold. Expected cells below five
are insufficient data. An SRM failure makes the experiment invalid and
non-decision-grade regardless of effect estimate; this release has no waiver.
Health and treatment estimate are separate objects. Missing/pending/invalid
outcomes remain visible in the ITT denominator. Only a metric's explicit zero
policy imputes zero. Otherwise an observed-only estimate is diagnostic, never
decision-grade. Rejected relevant facts invalidate health; unresolved evidence,
insufficient data or an open horizon prevent decision-grade reporting.

A wall clock, ClickHouse completion marker, trace or mutable caller parameter cannot
prove plan preregistration or event-time completeness. A replaceable, independently
trusted ClosureSource attests both for the exact plan/projection digests and a
closed-through watermark. Scope authorization, immutable preregistration storage,
lateness/completeness policy and attestation custody belong to that adapter's
deployment, not to untrusted evidence. No adapter or missing attestation means
preview-only results. The initial CLI intentionally supplies no closure adapter.
Neither closure nor a decision-grade result grants experiment lifecycle or Run
authority, and neither stops traffic.

## Consequences

The Go library and local preview/A/A CLI are a bounded correctness baseline over
complete ledger generations, not a distributed statistics service or a new
ClickHouse authority. Production closure persistence and authenticated serving
remain integration work. Future correction/retraction policy must preserve input
identity and never silently replace the preregistered population.

Gonum is a direct dependency for the tested Student-t quantile implementation;
we do not maintain a custom inverse incomplete-beta algorithm. Development-only
SciPy/statsmodels generate independent numerical fixtures. Deterministic synthetic
A/A qualification uses the actual Go assignment SDK and ledger, identical pipeline
references and outcomes independent of assignment. It does not publish production
experiments or establish power for real workloads. Guardrail inference, multiple
testing, covariate adjustment and sequential stopping are outside this release.

Dense projection validation adds a linear-time positive-match fast path for the
published ASCII identifier, digest, UTC suffix and rational patterns. Negative
answers and all other expressions still use the existing bounded ECMAScript
adapter, preserving published acceptance and lookahead support. This avoids
clock-dependent false rejections of repeated valid identifiers during analysis;
it does not increase the fallback's 100 ms execution budget or relax wire schemas.
