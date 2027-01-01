# Control plane v1 verification

Date: 2026-09-12

Scope: TODO.md's P0 control-plane section and the requested alignment to Go 1.26.0.

Implemented: PostgreSQL identity and registry tables, immutable publication,
scoped reference/artifact checks, audited operational changes, transactional
snapshot publication, scoped HTTP API, and primary Go SDK polling/cache/durable
assignment adapters. Public metadata/control schemas and OpenAPI are independently
versioned; historical semantic and assignment schemas are unchanged.

Validation performed:

- `go version` reported `go1.26.0 linux/amd64` after selecting the requested toolchain.
- `make verify PYTHON=.venv/bin/python` passed: 22 Python-driven schema/SDK tests,
  Go unit tests under `-race`, `go vet`, formatting checks, and assignment-vector
  drift detection. The original Go/Python/Node assignment conformance remains green.
- `make verify-postgres` passed against a disposable `postgres:16.13-alpine`
  container. The migration was applied twice to verify idempotence. The test
  covered registry publication, exact retries, immutable-row enforcement, invalid
  allocations/components/metric units, unresolved and cross-scope references,
  artifact byte/digest mismatch, and dataset metadata persistence.
- PostgreSQL integration also covered atomic rollback when audit insertion fails,
  stale-iteration operational-update rejection, concurrent snapshot revisions,
  authenticated snapshot polling, ETag refresh, and workflow pin retention after
  closing/reopening the local database and loading a newer iteration.
- Unit tests covered credential/scope authorization before repository access,
  invalid refresh preservation, cache authentication/tampering, redirect rejection,
  token exclusion from cached contents/errors, persistence retry, polling
  cancellation, concurrent durable assignment creation, and copy isolation.
- Publication encoding tests reject duplicate JSON members, invalid Unicode, and
  impossible dates, and preserve integer values above JavaScript's safe-integer
  range without rounding.
- Final whitespace checks passed; dependency changes are pinned in go.mod/go.sum.
  regexp2 is used through the schema validator's documented adapter to support the
  already published lookahead patterns without changing historical schemas.

The integration command removed its own temporary PostgreSQL container on exit.
It used synthetic artifacts and ephemeral test credentials; no production database,
provider credential, or deployment was accessed.

Not verified or implemented: a production deployment, external identity-provider
integration, S3-backed artifact resolution, real provider/model reproducibility,
cross-process sharing of a bbolt file, Python/Node persistence/polling adapters,
or publication of retained assignments into NATS/the event ledger. bbolt supports
concurrent clients in one owning process; other process layouts need an appropriate
application-owned adapter. The ledger remains the next P0 section.

## Iteration audit history acceptance

The [experiment quick start](../experiments.md#quick-start) used production
`xp-control` and disposable PostgreSQL. The publisher credential published
Iteration 1. A separate operator credential resumed and paused it through
the registry API. Chromium used the read credential and showed all three
changes in commit order with the authenticated actor and UTC time. Iteration
2 showed its own publication. The same records appeared after restarting
the control plane.

The acceptance test matched the iteration responses to the existing scope
audit records and checked anonymous, cross-scope, and missing-iteration
requests.

## Retained guardrails and exposure traces

`make verify-experiment-browser` opened the synthetic published iteration through
the production `xp-control` CLI against disposable PostgreSQL. Chromium matched
each arm's guardrail coverage and observed mean to the retained projection,
opened the selected exposure span in a disposable trace backend, and loaded the
next page of exposure events. The checks repeated after restarting with the next
ledger revision. The same credential was denied when any one scope component
changed, and the newer iteration had no evidence from Iteration 1.

## Assigned stateless receipt coverage

The serving telemetry quick start used a breaker-protected control and an
assignment-bound stateless candidate. Both used the production `xp-shadow`
CLI and ordinary serving endpoint with independent outside runtime fixtures.
The candidate received a plain stateless Turn, returned a valid failed
terminal receipt, and produced the normal HTTP 502. Chromium opened its
retained failure and corresponding runtime span after the lane exited.
The control's measured cost and runtime span remained available through the
same registry. The two-worker JetStream acceptance also passed with the
shared assignment binding code.
