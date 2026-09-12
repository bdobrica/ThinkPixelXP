# Deterministic assignment v1 verification

Date: 2026-09-12

Scope: TODO.md's P0 deterministic assignment section, including the requested Go
SDK alongside Python and Node.js. Go is the primary reference integration SDK.

Implemented: `xp-sha256-v1`, a separately versioned DecisionSnapshot schema,
strict local snapshot refresh with last-known-good retention, independent enrollment
and variant hashing, all four subject scopes, retained assignment facts, workflow
pins, local eligibility/store ports, and in-memory store implementations.

Validation performed with Python 3.13.5, Node.js 24.11.1, and Go 1.24.10:

- Focused assignment suite passed across all three SDKs.
- `make verify PYTHON=.venv/bin/python` passed: 20 Python-driven tests (including
  the 9 historical semantic tests), 3 Go tests under the race detector, `go vet`,
  Go formatting checks, and generated-vector drift detection.
- Twelve golden cases check exact framing bytes, salt, hashes, buckets, and
  selected variants. Additional cases check unsigned arithmetic and allocation
  boundaries, including 1/9999 and 50/50 splits.
- Cross-language lifecycle tests exercise 200 subjects through traffic levels
  0%, 10%, 50%, 100%, and 0%, preserving retained facts through decreases.
- Tests cover no-config startup, refresh outages, pause/resume, unknown versions,
  malformed snapshots, scoped isolation, rollback/ID reuse rejection, immutable
  iteration edits, eligibility failures, excluded non-production purposes,
  caller mutation isolation, workflow pins across iteration changes, and client
  recreation with a retained store.
- Concurrent Go and Python decisions preserve a single original assignment.
  Go race tests also overlap decisions with snapshot refresh.
- Review found Go's permissive handling of unpaired Unicode escapes; explicit
  rejection and a shared regression test now align all three SDKs.

The original semantic schema and its fixtures were not changed. SDK-produced
Assignment payloads are validated against that original schema during conformance
tests. The new snapshot contract is opt-in and requires no semantic-wire migration.

Limits: no live provider, deployed control plane, polling transport, signature
verification, database migration, durable store adapter, or ledger publication was
tested or implemented. In-memory state survives client recreation only when the
store object is retained; it does not survive process loss. Application-owned
local durable adapters and authenticated snapshot publication remain explicit
follow-up work. Synthetic artifact digests are not resolved during these tests.
