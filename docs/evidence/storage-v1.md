# S3 storage verification evidence

Date: 2026-09-12

Implementation: [ADR 0010](../adr/0010-scoped-object-storage.md),
[storage contract](../contracts/storage.md), [run guide](../storage.md).

## Executed

- Focused Go race tests for object storage, control/ledger artifact adapters and
  affected commands passed. Final aggregate verification includes the later
  resolver and failure-path tests as well.
- `make verify PYTHON=.venv/bin/python` passed: assignment generator drift check,
  25 Python contract/assignment tests, all Go race tests, `go vet ./...`, and
  formatting checks. Historical wire fixtures remain unchanged. An initial new
  resolver test used a string instead of the published locator pointer type;
  it was corrected before the successful final gate.
- `make verify-storage` passed against disposable RustFS `1.0.0-rc.5`, using
  temporary generated credentials and a synthetic dedicated bucket. Pulled image
  digest: `sha256:c36b3efea3d1e503f1a2581abd0e7611e0e5820dd30e1850a52384b3fc52bda4`.
  Tests cover verified PUT/GET/HEAD, identical retries, rejection of an actual
  conflicting conditional PUT without changing existing bytes, paginated/prefix
  listing, cross-scope same-digest misses, working signed GET, denied-by-default
  deletion and exact-key retention-authorized deletion. Test containers, synthetic
  objects and temporary credential files were cleaned up.
- Local HTTP tests cover corrupt/oversized reads, foreign listing rejection,
  invalid request rejection before I/O, credential file bounds/permissions,
  redacted backend failures, redirect refusal and retention lease release after
  a failed delete. Resolver tests cover ignored untrusted locators, scope routing,
  the unchanged directory default and no fallback from invalid S3 configuration.
  Ledger tests distinguish missing references from backend/deadline errors.
- `docker compose --profile storage config --quiet` and shell syntax checks for
  both storage scripts passed. Final whitespace review accounts for the existing
  user-owned CRLF-only PLAN working-tree change, which is not part of this commit.

## Limits

AWS S3/another external backend was **not** tested: no dedicated external test
bucket or credentials were supplied. `make verify-storage-external` is available
for explicit qualification and performs synthetic writes/deletes.

The live gate uses the pinned image directly with ephemeral storage; the persistent
Compose deployment was configuration-validated, not started. No production IAM,
Object Lock, backup/restore, durable retention coordinator, volume restart,
large-object throughput, or end-to-end PostgreSQL-plus-S3 deployment was qualified.
Existing broader database/event integration gates were not rerun separately; their
ordinary Go tests are included in the aggregate gate. No generated schema or
historical evidence was rewritten, and no service deployment was changed.
