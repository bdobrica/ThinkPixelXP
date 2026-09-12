# P0 ledger and materialization verification

Date: 2026-09-12

Scope: [ADR 0005](../adr/0005-ledger-materialization.md),
[ledger contract](../contracts/ledger.md), [run guide](../ledger.md).

## Executed verification

- `go version`: Go 1.26.0. No dependency or toolchain changes were needed.
- `make verify PYTHON=.venv/bin/python` passed: 25 Python tests, unchanged
  Go/Python/Node.js assignment vectors, all Go race tests, `go vet`, and gofmt.
- Focused ledger tests verified:
  - all five evidence kinds, delayed references/outcomes, fallback preservation,
    trace/span retention, and one unit despite 25 exposure/span records;
  - all four randomization units and runtime workflow identity/pin agreement;
  - missing pins becoming resolvable without new events and rejected pin removal;
  - exact half-open windows, sub-nanosecond boundaries, lexical event-ID ties,
    binary any/last, continuous sum/mean/last, integers above 2^53 and exact 1/3;
  - empty-window policies, invalid outcome types, explicit feedback/evaluation
    mappings, evaluator output validation and failed scores not becoming zero;
  - event, assignment and evaluation deduplication, ambiguous assignment IDs
    withholding a unit, and arrival-order-independent projection;
  - snapshot order/locator independence, scoped references, digest mismatch and
    refused external schema retrieval;
  - replay after close/reopen, retained immutable references through backend
    outage, reference-only generation updates, stale-writer rejection,
    cancellation, capacity rollback and refusal to repurpose a raw inbox;
  - workflow-file scope/path checks and denied root-escaping symlinks.
- `make verify-ledger` passed against real PostgreSQL 16.13 and NATS 2.14.6:
  scoped publication/migration → actual historical decision snapshot → JetStream
  → durable raw inbox → ledger projection. The test delivered an outcome before
  its assignment, retained ten fallback exposures with distinct span IDs at weight
  one, forced real duplicate redelivery after raw commit, reopened the projection,
  enforced the published metric type, and replayed retained references with the
  registry connection closed. Invalid raw evidence was not deleted.
- `make verify-nats` passed all nine existing JetStream integration subtests.
- `make verify-postgres` passed all five existing control-plane integration subtests.
- `bash -n scripts/test_ledger.sh` and final whitespace checks passed.

The integration scripts stopped/removed only their own disposable containers.
Evidence and artifacts were synthetic; no production credentials or runtime
payloads were used. Original semantic schemas/fixtures, assignment snapshots and
conformance vectors remain unchanged. New schemas are independent opt-in releases.

## Not claimed

The initial single-owner bbolt materializer is a bounded full-scope correctness
adapter, defaulting to 10,000 facts / 64 MiB. These checks do not qualify production
throughput, incremental ClickHouse operation, machine-loss/cluster failover,
backups, archival or retention deletion. File reopen is not a power-loss test.

Rows remain provisional. Watermarks/finalization, SRM, confidence intervals,
experiment-health decisions and feedback response-rate reporting remain pending.
Workflow documents and authenticated registry/artifact access remain integration
setup; XP does not create workflows or expand Run authority. Automatic atomic
submission from retained SDK assignments is still a separate application boundary.
