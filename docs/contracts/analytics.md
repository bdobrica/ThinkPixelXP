# Analytical layer v1

[ADR 0007](../adr/0007-clickhouse-analytics.md) defines this opt-in analytical
surface. [DDL 001](../../analytics/clickhouse/migrations/001_analytics.sql) is the
canonical SQL schema. Semantic evidence, ledger projection, assignment and
telemetry releases are unchanged. The separate [serving telemetry adapter](serving-latency.md)
reads measured duration and cost for protected serving lanes. MUST/MUST NOT
requirements here are normative.

## Inputs, identity and completion

The sink accepts committed ledger-projection 1.0.0 documents from a trusted
reconciler. Structural validation is required but does not replace its reference
checks. It MUST NOT accept arbitrary client-supplied projections as validated facts.
The sink's configured scope MUST match the projection. Credentials and deployment
authorization are independent of scope fields and propagated experiment context.

A generation ID is lowercase SHA-256 of the Go JSON serialization of the complete
ledger projection, including revision and retained references. It is an adapter
identity, not a new cross-language evidence canonicalization algorithm. A revision
is from the durable ledger, not wall-clock time or NATS delivery order. Retrying
that generation writes the same rows. A changed reference can legitimately create
a new generation with the same raw source digest.

All data tables use ReplacingMergeTree with sorting identity
`(organization_id, project_id, environment_id, generation, row_id)`.
`generations_v1` completes a scope/revision/content identity only after every table
insert succeeds. Operators MUST preserve the DDL's insert/directory/merge fsync
settings. Readers MUST capture the newest committed generation once and use it
on all related queries, with `FINAL` for row deduplication. Partial tables,
old generations and duplicates MUST NOT enter a current population. An empty
new unit table correctly removes all units invalidated by later reconciliation.
Queries MUST fail on capacity/transport/decoding errors rather than returning a
silently truncated population. A generation older than the ledger remains visibly
identified by revision and source digest, never described as current/finalized.

One durable ledger and exporter owner per scope is required. Concurrent independent
owners or asynchronously replicated/load-balanced servers are unsupported. Current
revision content conflicts and decreasing revisions fail. Restoration/rebuild must
preserve lineage or use a fresh analytical database. Tables are append-only here;
automatic deletion, TTL, compaction and backup are not implemented. Operators own
capacity and retention. Raw authoritative evidence MUST remain available for replay.

## Tables

| Table | Rows and meaning |
| --- | --- |
| `raw_events_v1` | One event ID per generation, all validation states; JSON envelope value, exact producer `occurred_at`, separate first `received_at`. Byte-for-byte originals remain in the inbox. |
| `facts_v1` | One classified event; indexed assignment, experiment/version, variant, purpose, state/reason and unchanged v1 Fact JSON. |
| `units_v1` | One scope/iteration/subject unit, assigned treatment and `weight=1`; unchanged v1 Unit JSON retains measurement rationals and provenance. |
| `operations_v1` | Counter rows by scoped experiment/version/variant/purpose/metric. Counts are diagnostic events, not independent samples. |
| `health_v1` | Evidence-quality and coverage counters, separate from estimates or statistical qualification. |
| `traces_v1` | One event link with trace/span, assignment, purpose, workflow, state and event time. This is selected evidence correlation, not complete OTel span storage. |
| `generations_v1` | Completed scope/revision, generation ID and source digest. |

Raw/fact/trace row IDs are event IDs. Unit row IDs hash the experiment/version and
Subject JSON tuple; counter row IDs hash their table and dimension tuple. Scope
columns remain part of every storage identity and query predicate. A trace may
link several events/assignments; an assignment may link several traces. Neither
cardinality relationship changes sample weight.

Timestamps remain strings because semantic v1 permits precision/range beyond
DateTime64. SQL lexical timestamp sorting is not the authoritative event-time
order; the ledger has already applied exact window/order rules. Continuous
measurements remain numerator/denominator decimal strings inside `unit`, with no
Float64 conversion. Explicit measurement states and original assignment survive.

Operational metric names:

- `events.<kind>.<state>`: retained event count, including duplicate assignment
  claims with different event IDs (not subject count).
- `exposures.deviated`: valid exposure events with at least one protocol deviation.
- `evaluations.<status>`: valid completed/failed/replay-diverged evaluation events.

Health metric names:

- `units.assigned`, `units.exposed`, `units.deviated`: production units; each unit
  contributes at most one to each counter, irrespective of exposure/span count.
- `measurements.<metric_id>@<version>.<state>`: count of unit measurements by the
  immutable measurement identity and ledger state.
- `facts.pending`, `facts.rejected`: retained unresolved/invalid facts, not a
  count of independent subjects or an SRM diagnosis.

Missing reconciled experiment/variant dimensions use empty strings and version
zero as **unresolved diagnostic dimensions**, never invented published identities.
Such rows must remain visible, not disappear through a join on published variants.
Rows describe observed evidence only; an absent variant row does not establish
expected allocation, healthy enrollment or sufficient sample size. Measurements
with zero policy remain distinguishable from observed outcomes. No freshness
threshold, SRM p-value, health approval or treatment estimate is inferred.

## Query port and CLI

`clickhouse.Client.Read(ctx, authorizedScope, table)` permits only the six fixed
data-table names. It returns a `Report` with `schema_version="1.0.0"`,
`provisional=true`, `table`, `revision`, `generation`, `source_digest`, and `rows`.
Rows match the DDL column names. Counts/versions are JSON integers; consumers MUST
preserve their precision. `unit`, `fact` and `envelope` are JSON **strings** whose
decoded contents retain their original versioned contract. There is no implied
schema evolution through unknown fields. Empty analytical state is revision zero,
empty generation/digest and an empty row list; it is not an empty experiment result.

`TraceAssignments(ctx, authorizedScope, traceID)` validates a semantic v1 trace ID
and selects valid links and assignment facts in the same committed generation.
It returns the captured Generation and distinct v1 Facts sorted by assignment ID;
the smallest event ID represents identical repeated assignment facts. Pending or
rejected claims are excluded. Missing links return no matches, never inferred
subjects. The CLI `trace` result has `schema_version="1.0.0"`, `provisional=true`,
`generation` (the Generation object) and `assignments` (the Fact array).

The CLI is an operator client, not a public unauthenticated API. Services embedding
these ports MUST authorize the requested scope before querying. Database service
credentials MUST be tenant-limited through grants/row policies or database
isolation; Go predicates are defense in depth, not a substitute for database ACLs.
Runtime export needs SELECT/INSERT only; migration privileges remain separate.

Response size is bounded to 64 MiB and reads to 10,000 rows; over-limit queries
return a capacity/unavailable error, not partial success. Input projections are
also capped at 64 MiB. Tables retain all complete generations until an explicit
retention workflow is supplied. Incremental reconciliation/export and paginated
high-volume query paths remain necessary for production-scale populations.
