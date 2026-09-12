# ClickHouse analytical layer v1 verification

Date: 2026-09-12. Go 1.26.0 linux/amd64; Python virtual environment and independent
Node.js conformance runner; disposable local Docker services.

Implemented surface: [ADR 0007](../adr/0007-clickhouse-analytics.md),
[analytical contract](../contracts/analytics.md),
[DDL 001](../../analytics/clickhouse/migrations/001_analytics.sql) and
[run guide](../analytics.md). No new Go dependency or historical wire migration.

## Verification performed

- `make verify PYTHON=.venv/bin/python`: passed. Includes 25 Python contract/SDK
  tests, independent Go/Python/Node assignment vectors, all Go race tests,
  `go vet ./...` and formatting (now including `analytics/`). Ordinary Go test
  runs skip live integrations unless their dedicated environment variables exist.
- `make verify-clickhouse`: passed against ClickHouse 25.8.8.26. The script verifies
  the real initialized HTTP endpoint/database, not the image's temporary bootstrap
  server, and runs synthetic tests against its own disposable container.
- Additive migrations, including insert/directory/merge fsync settings, passed
  twice. Repeated publication and explicit duplicate unit inserts with background
  merges stopped still yielded one query-visible unit through FINAL.
- Injected a failure after earlier tables were written and before units completed:
  readers retained the prior generation. Retry completed the new generation without
  duplicated rows. Also injected a lost completion-marker response after upstream
  commit; retry recognized the committed generation.
- Reopening a client retained retry identity. Decreasing revisions and conflicting
  reuse of the current revision were rejected. A newer generation with an
  invalidated assignment removed its old unit from current queries and exposed
  rejected evidence in health.
- Exact rational values (including a numerator beyond Float64 exact range) survived
  serialization/storage. Duplicate fact/unit identities, invalid weight/release and
  scope mismatches failed validation. Queries reject invalid table/trace identifiers,
  forbid redirects and insecure non-local connection configuration, and do not
  expose rows from another configured scope.
- The same live gate ran the PostgreSQL 16.13 → JetStream/NATS 2.14.6 → raw inbox →
  reference-reconciled ledger → ClickHouse integration. It covered out-of-order
  outcomes, ten fallback exposures, one weight-one unit, trace-to-original-assignment
  SQL lookup, NATS redelivery, projection reopen and rejected metric evidence.
- Worker tests verified empty bootstrap and retry after sink failure without new
  evidence. `docker compose config --quiet` and `bash -n scripts/test_clickhouse.sh`
  passed. Diff review checked unrelated edits, sensitive payloads and contract drift.

## Explicit limits

This is single-server, single-ledger-owner complete-generation materialization,
not distributed publication or incremental production-throughput qualification.
Full-scope reconciliation and the 64 MiB projection cap remain; query bounds fail
instead of truncating. The adapter has no automatic retention/compaction and no
full OTLP span capture. Operational counters use existing versioned evidence;
cost/token/latency capture requires a future contract-backed adapter.

Production database ACLs/TLS, backup restoration, power-loss durability, capacity
scaling and multi-replica behavior were not deployed or qualified. Health counters
are descriptive only: no SRM, confidence interval, experiment approval or Run
authority follows from them. Disposable test containers were removed; development
volumes and retained raw evidence were not deleted.
