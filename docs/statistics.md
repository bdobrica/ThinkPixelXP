# Statistics and experiment health

The Go `statistics` package analyzes the published primary metric from a complete
ledger generation. See the [contract](contracts/statistics.md) for estimators,
population, health and trust boundaries; [ADR 0008](adr/0008-fixed-horizon-statistics.md)
records the decision. Use Go 1.26.0.

## Local preview

Export one complete committed `ledger.Repository.Load()` result using the ledger
owner's authorized integration (not several independent ClickHouse table queries).
Retain its references and original fact envelopes. Keep input files in operator-owned
storage: they contain subject-level evidence and are not safe public diagnostics.

```sh
export XP_ORGANIZATION_ID=org-demo XP_PROJECT_ID=project-demo XP_ENVIRONMENT_ID=test
go run ./cmd/xp-statistics analyze plan.json projection.json
```

The plan follows [plan.schema.json](../contracts/statistics/v1/plan.schema.json).
The command reads bounded schema-validated files, writes the result to stdout, has
no network/database write authority and always reports `evidence_not_closed`.
Successful execution does not mean decision-grade health: inspect `health`.

For a service integration, call `statistics.Analyze` behind your authenticated
scope boundary. Supply a trusted `ClosureSource` backed by immutable pre-enrollment
plan registration and a real evidence-completeness policy. Never fabricate closure
from current time, successful ingestion or the ClickHouse generation marker.
The library checks digest binding and watermarks; implementing and securing the
attestation store is deployment work. There is deliberately no CLI flag for
claiming closure. Assignment and traffic continue independently of statistics.

The [experiment overview](experiments.md) shows each arm's planned allocation
and the CLI's assignment balance check. It counts subjects with at least one
valid exposure, grouped by assigned variant. The primary metric panel displays
the CLI's candidate-minus-control estimate and confidence interval. Binary
results are shown in percentage points and continuous results in metric units.
The browser labels provisional results using the same evidence health and
reasons as the CLI. Its UTC computation timestamp and ledger revision come
from the analysis result.

## Synthetic A/A and verification

Generate A/A fixtures with the source-only `xp-aa` tool. Supply the generated
plan and projection as external input files for `xp-statistics analyze`.

```sh
go run ./tools/xp-aa 7 400 user binary
make verify PYTHON=.venv/bin/python
.venv/bin/python -m pip install -r requirements-statistics-dev.txt
make verify-statistics PYTHON=.venv/bin/python
```

`xp-aa SEED N UNIT KIND` emits a synthetic `{plan, projection}` bundle. Supported units
are request, user, session and workflow_instance; kinds are binary and continuous;
N is 1–10,000. Both arms reference the same pipeline. The fixture records
exposures for a subset of subjects and outcomes for all assigned subjects.
Production-purpose evidence exists only in the isolated `aa-synthetic`
qualification scope so the fixture exercises the ordinary ITT path. The
generator never contacts or publishes to production systems.
Use a JSON tool to split the bundle into files if needed. No generated subject IDs
or random outcomes come from real users.

Use `xp-aa -next 420 7 400 user binary` to commit two synthetic generations in
a disposable ledger. The bundle includes the second export as `next_projection`.
Both exports use the same plan and published definitions. The second includes
the first generation's facts and the additional subjects.

Ordinary Go tests consume committed numerical vectors without Python numerical
dependencies. `make verify-statistics` also checks their independent regeneration
and runs 100 deterministic seeds × 400 user units for each metric kind, under the
race detector. The prespecified qualification bounds are at most 12 zero-excluding
95% intervals and two SRM failures per 100 null experiments; absolute average bias
at most 0.03 for binary or 0.08 for continuous outcomes. These are bounded regression
checks, not production power/coverage certification. All four randomization units,
fallback coverage and repeated spans have separate integration checks.

Regenerate numerical fixtures after an intentional method/dependency change with
`.venv/bin/python scripts/generate_statistics_vectors.py`, review the diff, then
run both verification targets. SciPy warns about precision loss for the intentional
constant-arm test; the other arm has nonzero variance and the Welch interval is
defined. Do not alter qualification thresholds in response to observed failures.

Independent numerical references: [SciPy Welch t-test and confidence interval](https://docs.scipy.org/doc/scipy-1.17.0/reference/generated/scipy.stats.ttest_ind.html),
[statsmodels Newcombe proportion-difference interval](https://www.statsmodels.org/stable/generated/statsmodels.stats.proportion.confint_proportions_2indep.html),
[NIST difference-of-means interval](https://itl.nist.gov/div898/software/dataplot/refman1/auxillar/diffmean.htm),
and [Microsoft's SRM diagnostic guidance](https://www.microsoft.com/en-us/research/articles/diagnosing-sample-ratio-mismatch-in-a-b-testing/).

Verification evidence and explicit deployment limits live in
[statistics-v1.md](evidence/statistics-v1.md). Production closure storage, live analytics-backed
query serving, late-correction/retraction workflows, throughput qualification,
guardrail inference and sequential methods are not supplied by this release.
