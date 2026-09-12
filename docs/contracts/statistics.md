# Statistics contract 1.0.0

Normative basis: [ADR 0008](../adr/0008-fixed-horizon-statistics.md),
[semantic contracts](semantics.md), and [ledger contract](ledger.md).

## Inputs and trust boundary

The closed [plan schema](../../contracts/statistics/v1/plan.schema.json) has identity
`urn:thinkpixel:xp:analysis-plan:1.0.0`. The independently versioned
[result schema](../../contracts/statistics/v1/result.schema.json) has identity
`urn:thinkpixel:xp:analysis-result:1.0.0`. Writers emit exactly `1.0.0`; readers
reject unknown releases/fields. No previous wire release or database is migrated.

`statistics.Analyze(ctx, scope, plan, projection, now, closure)` consumes one
trusted committed ledger generation (at most 64 MiB encoded). It does not approve
raw evidence or verify an arbitrary caller's fabricated projection. The projection,
retained publications, classification and measurement provenance must come from
the normal ledger owner. Scope is supplied by the authorized adapter, not inferred
from a trace/header. Input and retained-reference scope mismatches, conflicting
assignments, duplicate units and incompatible metric/variant identity fail closed.

The plan binds an immutable experiment version and its immutable primary metric.
Control and candidate are distinct variant IDs, not inferred alphabetically. The
metric's analysis unit must equal the randomization unit. Registered time precedes
enrollment start; the half-open cohort is `[enrollment_start, enrollment_end)`.
`analysis_at >= enrollment_end + window_seconds`. UTC timestamps retain all
fractional digits in comparisons, including precision beyond nanoseconds.

SRM alpha is explicitly required, between `1e-12` and `0.05`; recommended default
is `statistics.DefaultSRMAlpha = 0.0005`. `min_per_variant` is explicitly required,
30 through 10,000,000; recommended default is `statistics.DefaultMinimum = 100`.
These settings and the horizon are fixed before enrollment, not tuned on results.

`ClosureSource.Closure(ctx, scope, planDigest, projectionDigest)` is a trusted Go
integration port. A non-nil claim binds both requested digests and an event-time
`closed_through` watermark. It attests immutable preregistration of this exact plan
before enrollment **and** complete relevant evidence for the named projection
through that watermark, including source-mapping/reference reconciliation. A
watermark beyond `now` or different digest is an error. A nil source/claim, or
watermark before `analysis_at`, is not evidence closure. This port is not a public
self-assertion API; deployments must not implement it by copying request fields or
reading the clock. The engine does not itself provide a registration store,
cryptographic attestation or an ingestion watermark policy.

Digests are SHA-256 of Go `encoding/json` serialization of the typed Plan and
Projection (`statistics.Digest`). Projection reference bodies and RawMessage
envelopes participate in identity. This is **not** a cross-language canonical JSON
standard: adapters use the helper, retain exact typed inputs and do not recompute
digests from reformatted raw JSON. Source digest and durable revision are also
reported, but alone do not establish completeness.

## Population, estimates and health

Only valid production assignments for the scoped experiment/version and cohort
enroll. Identical repeated assignment evidence contributes once; different
assignment identities for one randomized subject fail closed. Each matching
ledger unit has weight one. Exposures, deviations and traces never change treatment
assignment or sample size. Shadow, offline, evaluation and replay do not enter the
production estimator. Source mapping and within-unit aggregation remain the ledger's
responsibility; statistics averages the resulting unit values, not event values.

Arms are ordered `[control, candidate]`. Each reports assigned, observed, explicit
zero, missing, pending and invalid counts, plus exposed/deviated subject coverage.
Missing units count as pending. Means and the absolute candidate-minus-control
difference use exact rational numerator/denominator strings. “Absolute” means an
additive effect, not the absolute value: a negative difference remains negative.
The binary difference is in probability units (multiply by 100 for percentage
points); continuous differences use the metric's original units.

| Surface | Rule |
| --- | --- |
| Binary interval | 95% Newcombe difference of independent Wilson score intervals; not a collapsing Wald interval at 0/1 |
| Continuous interval | 95% Welch t interval using exact centered sample variance and Satterthwaite degrees of freedom |
| Minimum | Observed plus explicit-zero units in **each** arm must reach the plan minimum |
| SRM | Pearson chi-square df=1; expected counts use published allocation weights and all assigned units; fail when `p < alpha` |
| Small SRM cells | Either expected count <5 gives `insufficient_data`, no p-value |
| Missingness | No implicit imputation; a partial estimate is `observed_only_diagnostic`, never decision-grade |
| Numeric limits | Input rational strings bounded to 4096 digits and aggregate intermediates to 65,536 bits; float overflow/underflow blocks intervals |
| Degeneracy | Both continuous sample variances zero gives `degenerate_variance`, exact difference but no interval |

An `available` estimate is not a health verdict. `health.state` is `ready`,
`not_ready`, or `invalid`, with sorted machine-readable reasons. Decision-grade
requires an available estimate, enough data, passed SRM, no missing/pending/invalid
selected measurements or unresolved relevant evidence, a reached horizon and
trusted closure. SRM failure, rejected relevant evidence or invalid measurements
produce `invalid`; no waiver is available. Unknown production evidence whose
assignment cannot be scoped away conservatively blocks health. An SRM pass is not
proof that all biases are absent.

Intervals before the horizon or without closure are previews; they must not be
used for optional stopping. Exposure coverage does not gate ITT by itself; excluding
unexposed subjects would change the estimand. No automatic winner selection,
multiple-comparison correction, guardrail inference, traffic stop/resume or runtime
authorization is implemented by this contract.
