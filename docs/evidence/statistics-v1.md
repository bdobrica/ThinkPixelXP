# Statistics and experiment health v1 verification

Date: 2026-09-12. Go 1.26.0 linux/amd64; Python 3.13 virtual environment.

Implemented surface: [ADR 0008](../adr/0008-fixed-horizon-statistics.md),
[statistics contract](../contracts/statistics.md), Go library, preview/A/A CLI,
independent plan/result schemas and [run guide](../statistics.md).

## Verification

- `make verify PYTHON=.venv/bin/python` passed: 25 Python tests and historical
  cross-SDK assignment vectors, all Go race tests, `go vet ./...` and formatting.
- `make verify-statistics PYTHON=.venv/bin/python` passed: independent numerical
  fixture regeneration check and the complete race-enabled statistics/A/A suite
  (500.8 seconds). Both binary and continuous null calibrations passed their fixed
  bounds after the input-isolation and ASCII-pattern fixes.
- Focused `go test ./contracts ./statistics ./cmd/xp-statistics` passed.
- Independent SciPy 1.17.0 and statsmodels 0.14.6 numerical vectors passed against
  Go intervals at absolute tolerance 1e-9: unequal-variance means, a constant arm,
  zero/all-one binary outcomes, unequal sizes and rare binary events. Fixture
  regeneration is checked separately; the constant-arm SciPy warning is expected.
- Deterministic A/A uses the actual Go SDK, identical published pipeline references,
  independently generated outcomes and ordinary ledger reconciliation. Across 100
  seeds × 400 subjects per metric: binary had six zero-excluding intervals and
  average difference -0.003418; continuous had four and average difference 0.007383.
  Neither had an SRM failure. The prespecified bounds were not changed after runs.
- Tests exercise all four randomization units, explicit arm ordering, original ITT
  assignment through exposure/deviation coverage, missing/zero/invalid measurements,
  withheld assignments, SRM failure with an available estimate, minimum sample
  states, purpose/scope isolation, half-open cohort boundaries beyond nanosecond
  precision, closure digest/watermark rejection, cancellation and unavailable
  numerical ranges. One hundred real exposure spans reconcile without increasing
  the 400 assigned subjects or changing their estimate.
- CLI tests generate a synthetic bundle, read schema-validated operator files,
  return a non-decision-grade preview, reject scope mismatch/duplicate fields and
  provide no closure self-assertion option. Unknown plan/result releases and an
  available interval without bounds are rejected.
- Regression review found and fixed caller-owned slice reuse during projection
  normalization. Tests now assert unchanged input digest after analysis. A dense
  race run also rejected the valid synthetic ID `seed-27` at an ASCII schema
  pattern. Published ASCII patterns now have a linear-time positive path; negatives
  retain the existing ECMAScript adapter and 100 ms budget. Compatibility cases
  cover Unicode, line endings, length boundaries, digest/rational strings and
  unchanged lookahead behavior. No diagnostic payload logging remains.

## Limits

This is bounded fixed-horizon primary-metric qualification, not a production power
study or validation for arbitrary heavy tails, clustered dependence, missingness,
multiple comparisons or sequential monitoring. The minimum sample setting is not
a power guarantee. Observed-only estimates are diagnostic; unsupported numerical
range or collapsed floating-point bounds do not become zero-width intervals.

Production immutable registration, authenticated closure storage/serving, source
completeness and lateness policy, correction/retraction workflows and throughput
remain deployment work. No production closure adapter, live service deployment,
new ClickHouse statistical query adapter, broker/database migration or live-provider
check was performed for this change. Existing live integrations are skipped by
ordinary Go tests unless their environment variables are provided. The CLI is
preview-only and no statistical result authorizes a Run or stops traffic.

## Phase 8 experiment overview acceptance

On 2027-01-01, `make verify-experiment-browser` ran the
[quick start](../experiments.md#quick-start) verbatim with the production
`xp-control` and `xp-statistics` binaries, disposable PostgreSQL, Chromium,
and the existing A/A bundle (seed 7, 400 binary user units). The registry and
browser showed variants A and B pinned to `identical` version 1. The browser,
ledger projection, and CLI agreed on 198 assigned to A and 202 to B, with zero
exposed subjects in both arms. The CLI and scoped preview returned
`not_ready` with `evidence_not_closed`, and the page explained the open evidence.
The preview returned 401 without a credential and 403 with a credential for
another scope. The browser cleared the credential after use and left it out of
the page URL. The existing shadow comparison browser acceptance also passed
with the shared Chromium test helper.

## Phase 8 scoped iteration history acceptance

On 2027-01-01, `make verify-experiment-browser` ran the updated
[quick start](../experiments.md#quick-start) in disposable PostgreSQL and
Chromium. It published both iterations through the production control-plane API.
After one scope lookup, the browser showed Synthetic A/A and marked iteration 2
as current. The candidate pinned `identical v2` and the analysis preview was
unavailable for that iteration. Selecting iteration 1 showed `identical v1` for
both arms and matched its CLI preview (198 and 202 assigned, zero exposed, and
evidence still open). Unauthenticated and wrong-scope list requests returned
401 and 403 respectively. The browser reused the credential for navigation
and cleared the token input.

## Phase 8 experiment health and primary metric acceptance

On 2027-01-01, `make verify-experiment-browser` ran the
[quick start](../experiments.md#quick-start) verbatim with the production CLI,
disposable PostgreSQL, and Chromium. It published the synthetic iterations
through the registry API and loaded the plan and ledger projection from
external files. For the historical iteration, the browser, retained
projection, and `xp-statistics` agreed on 148 exposed out of 198 assigned to
control and 152 exposed out of 202 assigned to candidate. Both arms had a
planned share of 50%. The sample-ratio check passed with a p-value of about
0.84148 against the plan threshold of 0.0005.

The browser identified candidate B and control A in the effect label. It
matched the CLI's effect of about −6.33 percentage points and 95% confidence
interval of −15.79 to 3.30 percentage points. It labeled the estimate
provisional and explained that evidence was still open. Switching to the
current iteration hid the historical panel.

## Phase 8 metric freshness acceptance

On 2027-01-01, `make verify-experiment-browser` ran both command blocks in
the [quick start](../experiments.md#quick-start) with Chromium, disposable
PostgreSQL, and the production CLI. The fixture tool committed two generations
through the ledger store and retained both exports. On revision 1, the
browser and CLI showed 400 assigned and 300 exposed subjects. After restarting
`xp-control` with revision 2, the same published iteration showed 420
assigned and 315 exposed subjects. The browser displayed each result's UTC
computation time and ledger revision. The second timestamp was newer and both
previews remained provisional with `evidence_not_closed`.
