# ClickHouse analytical layer

The initial analytical adapter publishes the validated ledger into ClickHouse and
provides scoped diagnostic queries. Read the [contract](contracts/analytics.md)
and [ADR 0007](adr/0007-clickhouse-analytics.md) before changing storage semantics.

```mermaid
flowchart LR
    N[NATS JetStream] --> I[Durable raw inbox]
    I --> R[Reference reconciliation]
    R --> L[Committed ledger generation]
    L --> X[Independent retrying exporter]
    X --> D[ClickHouse generation rows]
    D --> M[Completion marker]
    M --> Q[Scoped queries with FINAL]
```

ClickHouse outage makes analytics stale; it does not gate NATS raw custody,
assignment, serving, or local ledger reconciliation. Late outcomes, changed
reference classifications and withheld conflicting assignments become a new
complete generation. Failed partial exports are invisible to the query port.

## Local setup

```sh
docker compose up -d clickhouse
export XP_CLICKHOUSE_URL=http://127.0.0.1:8123
export XP_CLICKHOUSE_DATABASE=xp_analytics
export XP_ALLOW_LOOPBACK_CLICKHOUSE=1
export XP_ORGANIZATION_ID=org-demo
export XP_PROJECT_ID=project-demo
export XP_ENVIRONMENT_ID=test
go run ./cmd/xp-analytics migrate
```

Compose pins ClickHouse 25.8.8.26 with a durable named volume, 2 GiB container
limit and a 1.5 GB server memory bound. Only HTTP port 8123 is exposed on host
loopback. The database is `xp_analytics`; explicit loopback development uses the
`default` user without a password. Do not expose this configuration publicly or
attach untrusted containers to its network. Query/text logs are disabled locally;
no prompt/output or full OTel capture is added.

For non-local use, provide HTTPS and `XP_CLICKHOUSE_CREDENTIALS_FILE` pointing to
an external JSON file with `username` and `password`. Do not put credentials in
the endpoint URL or experiment metadata. Environment proxies and redirects are
disabled. The adapter uses verified platform TLS roots. Operators provision the
database first, then run migration with an appropriately privileged credential;
the consuming process only needs SELECT/INSERT on these versioned tables. Scope
row policies or database isolation remain required for database-level tenancy.

## NATS consumer integration

Use the existing [event](event-backbone.md) and [ledger](ledger.md) setup:
`XP_EVENT_STORE`, `XP_LEDGER_STORE`, XP's PostgreSQL registry/artifact access and
the independently authorized NATS scope/credentials are unchanged. Set the
ClickHouse variables above on `go run ./cmd/xp-events consume` to enable the
additional worker. ClickHouse without a configured ledger store is rejected.

The exporter checks the latest durable projection every five seconds, even when
no new NATS messages arrive. It does not migrate tables at startup. Missing tables
or a disconnected ClickHouse cause a generic retry warning and leave the previous
analytical generation available. Durable source/projection volumes remain essential.
One process owns the scoped inbox/projection and exporter; do not run competing
exporters from independent ledger files for the same scope.

## Queries

```sh
go run ./cmd/xp-analytics health
go run ./cmd/xp-analytics operations
go run ./cmd/xp-analytics units
go run ./cmd/xp-analytics trace 11111111111111111111111111111111
```

Results carry the materialized generation/revision and are explicitly provisional.
The trace command follows selected evidence links to unique original assignments,
not spans to experimental subjects. Health exposes coverage and invalid/pending
evidence, not an SRM gate or a decision-grade result. Operational metrics count
available events/deviations/evaluation statuses; cost/tokens/latency are not guessed
from timestamps or trace counts. There is no new HTTP service or UI in this change.

For custom SQL, resolve a scope's latest `generations_v1 FINAL` marker first and
filter every data table by that exact scope and generation with `FINAL`. Querying
physical rows across generations, or omitting FINAL before merges, is incorrect.
Use the typed adapter instead when possible. Unit measurement JSON retains exact
rationals; leave rounding to an explicit estimator/display policy.

## Verification and limits

```sh
make verify PYTHON=.venv/bin/python
make verify-clickhouse # Docker and curl; owns only disposable test containers
```

The live gate covers additive migration retries, logical dedup with merges stopped,
failure between table writes, retry/reopen, late revisions/retractions, scope
isolation and the real PostgreSQL → JetStream → ledger → ClickHouse path.
See the recorded [verification evidence](evidence/analytics-v1.md).

This adapter still uses the bounded full-scope ledger and complete-generation
exports, capped at 64 MiB per projection; reads fail beyond 10,000 rows / 64 MiB.
It does not claim production throughput or incremental materialization. Monitor
disk usage: completed and incomplete generation rows have no automatic TTL or
cleanup. Do not delete raw evidence to make space for derived data. To rebuild,
restore the original ledger lineage or export into a newly provisioned analytical
database; resetting a ledger revision against existing newer generations is rejected.

Full span storage/OTLP ingestion, distributed ClickHouse/quorum publication,
generation compaction, high-volume pagination, backup/restore qualification,
production ACL/TLS deployment, statistics and UI remain separate work.

Implementation references: ClickHouse's [HTTP interface](https://clickhouse.com/docs/interfaces/http)
and [ReplacingMergeTree semantics](https://clickhouse.com/docs/engines/table-engines/mergetree-family/replacingmergetree).
