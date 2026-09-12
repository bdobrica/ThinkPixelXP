# Running ledger reconciliation

The ledger validates retained raw evidence and produces durable, provisional
analysis-unit rows. See the [contract](contracts/ledger.md),
[ADR 0005](adr/0005-ledger-materialization.md), and
[event backbone setup](event-backbone.md).

## Enable in the consumer

Use the existing `xp-events consume` process, with its scoped NATS credentials,
durable consumer, and `XP_EVENT_STORE` raw inbox. Add:

- `XP_LEDGER_STORE`: a **different**, new durable projection file.
- `XP_DATABASE_URL`: XP's control-plane database, using a read-only runtime role
  permitted to resolve published definitions and historical snapshots.
- `XP_ARTIFACT_ROOT`: the trusted scoped artifact directory used by the control
  plane in default directory mode; access is read-only and measurement artifact
  bytes are digest-verified. Alternatively set `XP_ARTIFACT_BACKEND=s3` and the
  [storage configuration](storage.md). Missing keys remain pending references;
  S3 backend failures retain the previous projection, with no directory fallback.
- `XP_WORKFLOW_ROOT` when workflow evidence is used: trusted runtime-provided
  WorkflowInstance wire records, not access to a runtime database.

Then run:

```sh
go run ./cmd/xp-events consume
```

The process reconciles immediately and every five seconds while consuming raw
evidence independently. This also resolves pending references when no new event
arrives. Raw ACKs do not wait for materialization. Shutdown cancels and joins the
projector before closing the stores. Without `XP_LEDGER_STORE`, consumption keeps
its existing raw-only behavior.

`XP_LEDGER_MAX_RECORDS` (default 10000) and `XP_LEDGER_MAX_BYTES` (default 67108864)
control full-scope input/projection bounds. Do not run two processes against one
inbox or projection file. This initial full rebuild is intended for bounded MVP
qualification; larger retained populations need explicitly provisioned capacity
and the subsequent incremental analytical adapter. Capacity/backend errors retain
the old generation and log a sanitized reconciliation error. Treat that projection
as stale, not a fresh result; raw evidence continues to accumulate within its own
backbone limits. There is no automatic archive, compaction or retention deletion.

No serving decision, runtime authorization or workflow pin is issued by this
process. It reads only XP-owned registry data through the control service port;
the runtime supplies its own public workflow documents. Database credentials stay
outside event payloads, projections and agent state. Existing TLS/credential and
volume requirements from the control-plane/backbone run guides still apply.

## Runtime workflow adapter

The initial file adapter reads:

`XP_WORKFLOW_ROOT/<hex-org>/<hex-project>/<hex-environment>/<hex-workflow-id>.json`

Each token is lowercase hex of the exact ASCII ID. The root/hierarchy is trusted
operator-owned state; root-escaping symlinks are refused. Files contain the
unchanged semantic v1 `WorkflowInstance` document, supplied by the runtime or an
authorized integration. Runtime publishers should atomically replace a complete
document when appending pins. Preserve creation identity and every existing pin.
Absent files/pins remain pending; changed pins or creation identity fail validation.
An unavailable workflow adapter is not permission to infer pins from model output
or project membership.

## Embedded Go integration and reads

`ledger.Engine` accepts `Source`, `Registry`, `Artifacts`, and `Repository` ports.
The existing `backbone.Store` provides consistent raw snapshots; `ledger.Store`
provides transactional derived generations. `ledger/controladapter` connects XP
registry reads, scoped artifacts, and runtime workflow files without exposing
provider/storage types to ledger semantics. No new Go dependency is required.

Use `Engine.Reconcile(ctx)` for an explicit pass or `Engine.Run` for periodic work.
Use `Store.Load()` through the owning process to read a complete projection.
`Facts` exposes state/reason, original envelope JSON (including trace/span and
realized treatment), first receipt time, and resolved assignment/subject/experiment
identity. `Units` exposes weight-one subjects, assigned variants, exposure/deviation
links, metric states, exact values and contributing event IDs. Both are governed by
the versioned [projection schema](../contracts/ledger/v1/projection.schema.json).
No unauthenticated HTTP payload-dump endpoint is introduced.

Track pending/rejected facts and invalid/pending measurements before presenting
results. Valid rows alone are not statistical approval: SRM, finalization,
confidence intervals, ClickHouse queries and UI drill-down remain later sections.
Keep raw evidence and immutable artifacts for reconstruction; retained reference
copies are replay inputs on trusted storage, not independent publication authority.

## Verification

```sh
make verify PYTHON=.venv/bin/python
make verify-ledger
```

The integration target provisions isolated PostgreSQL and JetStream containers,
publishes synthetic definitions, ingests out-of-order evidence, forces real broker
redelivery, and verifies persisted materialization and resolved metric enforcement.
It removes only its own disposable containers. It does not deploy to production,
exercise a three-node failure scenario or qualify production throughput.
