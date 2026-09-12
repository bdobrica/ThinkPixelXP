# ADR 0007: Complete-generation ClickHouse analytical projections

Status: Accepted

Date: 2026-09-12

## Decision

Materialize ClickHouse from committed, reference-validated ledger generations,
not from an insert-triggered aggregation of unvalidated NATS deliveries. Preserve
the existing NATS → atomic raw inbox → reconciler boundary. An independent worker
exports the latest durable projection and retries while raw ingestion and serving
continue. ClickHouse is reconstructable derived storage, never evidence or Run
authority. Raw byte identity remains in the original inbox; analytical raw-event
rows preserve JSON values and separate original/receipt timestamps.

Use versioned raw-event, fact, unit, operational-counter, health-counter and selected
trace-link tables, behind a sink/query adapter. Preserve exact rational measurement
JSON and full timestamp strings; no conversion to floating-point values or bounded
ClickHouse DateTime types changes historical semantics. Original assigned treatment
and weight one survive fallback. Traces cannot create analytical units.

Publish deterministic content-addressed generations. Insert all rows synchronously,
then append a completion marker containing the durable ledger revision and content
digest. Tables enable insert, directory and merge fsync; this favors local
durability over write throughput and does not qualify hardware failure recovery.
Readers capture one committed generation and query only its rows with
`FINAL`. ReplacingMergeTree sorting identities include scope, generation and row
identity; logical deduplication never depends on merges or short insert/broker
dedup windows. Failed partial generations stay invisible; retry is idempotent.
A complete newer generation can retract previously materialized invalid units.

The initial adapter targets one ClickHouse server and one durable ledger/exporter
owner per scope. A process-local mutex serializes publishing; deployment ownership
and the existing bbolt lock prevent independent producer lineages. Reject decreasing
revisions or content reuse at the current revision. This is not distributed CAS,
replica quorum publication or protection against privileged database mutation.
Do not load-balance these queries across asynchronously replicated servers.

Operational tables count distinct retained event IDs by kind, classification and
purpose, plus valid deviation exposures and evaluation statuses. Health counters
report assigned/exposed/deviated units, measurement states and pending/rejected
facts. They do not compute SRM, confidence, finalization or decision-grade health.
Cost/token/latency ingestion needs a separately specified runtime/telemetry adapter;
do not invent those measurements from envelope timing or span counts.

## Consequences

No new Go dependency is required: the scope-bound adapter uses ClickHouse's HTTP
interface with parameterized values, synchronous inserts, response buffering,
bounded reads, TLS outside explicit literal-loopback development and external
credentials. Redirects and environment proxies are disabled. Operator migration
uses additive versioned DDL, separate from the consumer's runtime privileges.

This first analytical adapter intentionally reuses bounded full-scope reconciliation
and exports complete generations. It is a correctness baseline, not the planned
incremental/high-throughput qualification. Automatic generation retention/compaction,
distributed publication, full OTel trace storage and UI remain future work.
Single-server volume loss can be repaired by replaying retained evidence/projections;
replacing a local ledger with a reset revision requires an explicit rebuild into
a new analytical database or restoration of the original lineage.
