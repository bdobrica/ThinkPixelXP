# ThinkPixelXP — TODO

This file tracks implementation work for the MVP defined in `PLAN.md`.

Priority:

- **P0** — required for a trustworthy MVP core
- **P1** — required for the complete offline → shadow → online MVP lifecycle
- **P2** — hardening and usability
- **Later** — intentionally outside MVP

---

## Current implementation status

The P0 semantic contracts section is complete: definitions, compatibility policy,
and structural conformance fixtures are available in the
[v1 specification](docs/contracts/semantics.md),
[compatibility policy](docs/contracts/compatibility.md),
[verification evidence](docs/evidence/semantic-contracts-v1.md),
and [schema](contracts/v1/semantic.schema.json). Local deterministic assignment is
implemented in Go (primary), Python, and Node.js; see the [SDK guide](docs/sdk.md)
and [assignment contract](docs/contracts/assignment.md). The Go 1.26.0 control plane
now provides PostgreSQL registries, audited publication, snapshot distribution,
and primary Go SDK persistence/polling adapters; see the
[run guide](docs/control-plane.md). The scoped NATS JetStream backbone now provides
durable publishing, bounded spooling, and an idempotent raw consumer inbox; see the
[event run guide](docs/event-backbone.md). The ledger now reconciles references and
persists provisional weight-one analysis units in a bounded local projection; see
the [ledger guide](docs/ledger.md). Opt-in Go OpenTelemetry integration now provides
scoped span/context correlation, an external HTTP stripping boundary and a local
Collector; see the [telemetry guide](docs/telemetry.md). ClickHouse now stores
complete analytical generations with idempotent scoped queries and descriptive
health counters; see the [analytical guide](docs/analytics.md). Fixed-horizon primary
metric statistics and separate SRM/experiment health now have a Go implementation,
preview CLI and synthetic A/A qualification; see the [statistics guide](docs/statistics.md).
Operational circuit breakers now provide a durable Go exposure gate, resource
reservations, scoped abort/event adapters and audited operator resume; see the
[breaker guide](docs/breakers.md). Scoped immutable S3 storage and the local RustFS
profile are available; see the [storage guide](docs/storage.md). The initial
[offline runner](docs/offline.md) compares two published pipelines on one
[scenario snapshot](docs/datasets.md) and records deterministic evaluation evidence.
The [ThinkPixel adapter](docs/offline-thinkpixel.md) covers a single governed
turn with zero tools or a one-call binding.
Production preregistration/closure
adapters, late-correction policy, incremental throughput and analytical
retention/pagination remain explicit follow-up work.

## P0 — Deterministic assignment

- [x] Specify canonical hash input encoding.
- [x] Specify experiment salt derivation.
- [x] Specify bucket range and mapping.
- [x] Separate enrollment hash from variant-assignment hash.
- [x] Define manual traffic-ramp behavior.
- [x] Ensure ramps do not unexpectedly rebucket already enrolled subjects.
- [x] Support `request` randomization.
- [x] Support `user` randomization.
- [x] Support `session` randomization.
- [x] Support `workflow_instance` randomization/pinning.
- [x] Define last-known-good config behavior.
- [x] Create shared assignment conformance vectors.
- [x] Implement reference SDK (Go).
- [x] Add independent Python and Node.js SDKs to validate cross-language determinism.

The base SDKs provide in-memory stores. The primary Go SDK also has a durable
local bbolt adapter, tested across close/reopen and concurrent clients. One process
owns each database file; applications needing separate processes require another
local adapter or explicit sharding. These checks do not complete the end-to-end
MVP release checklist.

---

## P0 — Control plane

- [x] PostgreSQL schema for organizations/projects/environments.
- [x] PostgreSQL schema for experiments and immutable iterations.
- [x] PostgreSQL schema for pipeline manifests.
- [x] PostgreSQL schema for metric definitions.
- [x] PostgreSQL schema for evaluator definitions.
- [x] PostgreSQL schema for dataset metadata.
- [x] Implement experiment create/publish/pause/resume.
- [x] Implement immutable treatment publication.
- [x] Enforce scoped published references, unique component/variant IDs, allocation totals, and metric/randomization-unit agreement at publication.
- [x] Resolve immutable artifacts through adapters and verify their digests without exposing credentials.
- [x] Publish versioned config snapshots using the DecisionSnapshot contract.
- [x] Implement primary Go SDK config polling.
- [x] Implement ETag/version-based no-op refresh.
- [x] Persist and bootstrap last-known-good snapshots through an authenticated local cache adapter.
- [x] Integrate durable local assignment/workflow storage through the Go SDK's atomic store port.
- [x] Add audit records for experiment mutations.

The initial adapters use PostgreSQL, scoped filesystem artifacts, external service
credentials, and local bbolt storage. Deployment credentials/artifact provisioning
remain operator setup. Python/Node.js still use their existing snapshot/store ports.

---

## P0 — NATS JetStream event backbone

- [x] Add NATS to local development stack.
- [x] Enable/configure JetStream.
- [x] Define durable stream(s) for XP evidence.
- [x] Define subject naming convention.
- [x] Create `xp.assignment`.
- [x] Create `xp.exposure`.
- [x] Create `xp.outcome`.
- [x] Create `xp.feedback`.
- [x] Create `xp.evaluation`.
- [x] Decide tenant/project/environment subject-prefix strategy.
- [x] Enforce the v1 event envelope and mandatory `event_id` at ingestion.
- [x] Implement publisher retry behavior.
- [x] Implement idempotent consumer behavior.
- [x] Reject conflicting content for an existing scoped event or assignment ID; retain unresolved references for reconciliation.
- [x] Define retention policy for durable experiment evidence.
- [x] Define bounded local spool behavior when NATS is unavailable.
- [x] Add integration tests for duplicate redelivery.
- [x] Add integration tests for out-of-order delivery.
- [x] Add integration tests for delayed outcomes.

The five logical channels use versioned hex-encoded scope prefixes; see the
[transport contract](docs/contracts/event-backbone.md). Raw receipt alone does not
approve a fact for analysis; the separate ledger reconciles it. Initial bbolt
adapters use single-owner scoped files; production TLS/NATS permissions, persistent volumes and
three-node provisioning remain operator setup. Archival and automatic SDK emission
are not implemented; preserve failed assignment submissions at the integration
boundary until an atomic assignment/outbox adapter or reconciliation is supplied.

---

## P0 — Experiment ledger and materialization

- [x] Persist assignment facts.
- [x] Persist exposure facts.
- [x] Persist outcomes.
- [x] Persist feedback.
- [x] Persist evaluations.
- [x] Preserve assigned variant when realized treatment falls back.
- [x] Track fallback/protocol deviation.
- [x] Correlate event → assignment.
- [x] Correlate event → trace/span.
- [x] Correlate delayed outcome → subject/experiment.
- [x] Materialize one analysis record per configured analysis unit.
- [x] Prevent span/request amplification from changing sample weight.
- [x] Implement the v1 event-time rules and store ingestion time separately.
- [x] Enforce assignment, workflow, execution-purpose, and metric-value agreement against resolved references.
- [x] Add deduplication tests.

The initial reconciler persists atomic bbolt projections from a consistent raw
inbox view. Missing references remain pending; invalid evidence remains inspectable.
See the [ledger contract](docs/contracts/ledger.md) for exact windows, rational
values, explicit source mappings and withheld identity conflicts. Default full-scope
bounds are 10,000 facts / 64 MiB; larger retained populations require an explicit
capacity change or the pending incremental analytical adapter. Runtime workflow
documents, registry/artifact access and durable volumes remain operator/integration
setup. Rows are provisional: ClickHouse, watermarks/finalization, statistics and
decision-grade experiment health remain below.

---

## P0 — OpenTelemetry integration

- [x] Define XP semantic attribute namespace.
- [x] Emit `experiment.id`.
- [x] Emit `experiment.version`.
- [x] Emit `experiment.variant`.
- [x] Emit `experiment.assignment_id`.
- [x] Emit `pipeline.id`.
- [x] Emit `pipeline.version`.
- [x] Emit `execution.purpose`.
- [x] Propagate workflow identity.
- [x] Define experiment-context propagation format.
- [x] Strip internal experiment context before third-party calls by default.
- [x] Add OpenTelemetry Collector to local stack.
- [x] Validate trace → assignment drill-down.

The primary Go adapter is explicit opt-in: applications wire annotation, evidence
correlation and HTTP clients. Internal propagation requires independently authorized
scope/destinations; external HTTP calls strip XP context, baggage and tracestate.
Non-HTTP boundaries need equivalent adapters. Local Collector configuration and
synthetic OTLP export are tested; the Collector is not retained trace storage.
Bounded ledger lookup validates trace → distinct assignment correlation, including
unsampled traces, without changing unit weights. Production OTLP authentication,
TLS/redaction/exporter setup and scalable ClickHouse/UI query paths remain separate.

---

## P0 — ClickHouse analytical layer

- [x] Add ClickHouse to local development stack.
- [x] Define raw/materialized XP event tables.
- [x] Define analysis-unit table.
- [x] Define operational metric tables.
- [x] Define selected trace metadata table.
- [x] Implement materialization consumer from NATS.
- [x] Add idempotent inserts/deduplication strategy.
- [x] Add experiment-health materialization.
- [x] Add query path for trace drill-down.

The single-server adapter exports complete committed ledger generations from the
existing NATS consumer's durable inbox/reconciler. Completion markers and FINAL
queries prevent partial writes or duplicate inserts from becoming populations.
Operational metrics count available evidence/deviations/evaluation statuses;
health is coverage/measurement-state/pending/rejected evidence, not SRM approval.
Trace metadata is selected evidence correlation, not full OTLP span retention.
The source remains bounded full-scope reconciliation (64 MiB projection limit);
queries fail beyond 10,000 rows / 64 MiB rather than silently truncate. Production
throughput, distributed writers/replicas and operational deployment are not qualified.

### Analytical follow-up

- [ ] Incremental reconciliation/export and production-throughput qualification.
- [ ] Explicit generation retention/compaction and backup/restore qualification.
- [ ] Paginated high-volume analytical query paths.
- [ ] Full trace backend and runtime operational metric ingestion (cost/tokens/latency).

---

## P0 — Statistics and experiment health

- [x] Implement Intent-to-Treat population selection.
- [x] Implement binary metric aggregation.
- [x] Implement continuous metric aggregation.
- [x] Implement absolute treatment difference.
- [x] Implement 95% confidence intervals.
- [x] Implement fixed-horizon analysis.
- [x] Implement SRM test.
- [x] Define SRM threshold/configuration.
- [x] Mark unexplained SRM as experiment-invalid / non-decision-grade.
- [x] Separate experiment health from treatment estimate.
- [x] Add minimum sample/insufficient-data state.
- [x] Add A/A experiment generator.
- [x] Add automated A/A qualification suite.
- [x] Add tests proving repeated spans do not count as repeated experimental units.

Implemented as a bounded primary-metric Go analysis library over one trusted ledger
generation, with separate plan/result schemas, preview CLI and synthetic qualification.
See [ADR 0008](docs/adr/0008-fixed-horizon-statistics.md), the
[contract](docs/contracts/statistics.md) and [verification evidence](docs/evidence/statistics-v1.md).
The CLI cannot claim decision-grade closure. Deployment-owned immutable plan
registration, evidence-completeness adapters and correction/retraction workflows
remain integration work; this does not implement sequential stopping or guardrail inference.

---

## P0 — Operational circuit breakers

- [x] Add `max_cost_per_execution`.
- [x] Add `max_tokens_per_execution`.
- [x] Add `max_agent_turns`.
- [x] Add `max_tool_calls`.
- [x] Add `max_variant_spend_per_hour`.
- [x] Emit guardrail/circuit-breaker events.
- [x] Support execution abort.
- [x] Support automatic variant exposure pause.
- [x] Require explicit operator resume.
- [x] Audit automatic pause/resume actions.
- [x] Distinguish operational trip from statistical stopping.

Implemented as an opt-in single-owner Go exposure gate, not a global runtime kill
switch. See [ADR 0009](docs/adr/0009-operational-circuit-breakers.md), the
[contract](docs/contracts/breakers.md) and [verification evidence](docs/evidence/breakers-v1.md).
Deployments still integrate authenticated assignment/operator checks, conservative
provider bounds, runtime cancellation, common-owner routing and operational stream
ACLs/consumers. Distributed accounting, billing reconciliation and policy/retention
migrations remain follow-up work. Snapshot state changes never clear a gate latch.

---

## P0 — S3 abstraction / RustFS development storage

- [x] Define narrow object-storage interface.
- [x] Add RustFS to local development stack.
- [x] Configure development bucket(s).
- [x] Implement S3 client against RustFS.
- [x] Support `PutObject`.
- [x] Support `GetObject`.
- [x] Support `HeadObject`.
- [x] Support `DeleteObject` (retention-gated; disabled by default).
- [x] Support prefix/list operations required by datasets/artifacts.
- [x] Support presigned access if needed by UI/runner (short-lived GET; no current signed-PUT consumer).
- [x] Do not use RustFS-specific APIs in core domain code.
- [x] Add compatibility tests against RustFS.
- [x] Add optional compatibility test against AWS S3 or another S3 backend.
- [x] Define object-key naming by org/project/environment.
- [x] Define retention hooks.
- [x] Define tenant isolation policy.

Production retention/reference coordination, scoped IAM qualification, multipart
datasets and backend-specific durability/retention certification remain follow-up
work; the optional external-backend gate is available, not a claim of AWS qualification.

---

## P1 — Dataset and scenario model

- [x] Implement the dataset metadata registry.
- [x] Implement dataset snapshot creation and artifact retention for offline runs.
- [x] Implement scenario schema.
- [x] Add input payload.
- [x] Add initial-state/fixture reference.
- [x] Add expected state/outcomes.
- [x] Add max turns.
- [x] Add max tool calls.
- [x] Add max cost.
- [x] Add trial count.
- [x] Track scenario/dataset provenance.

Snapshots are bounded, self-contained artifacts. Production retention workers and
large-dataset sharding remain follow-up work. Operators publish prepared metadata
before selecting a snapshot for an offline run.

---

## P1 — Offline runner

The [live homelab comparison](docs/evidence/offline-v1.md#live-governed-homelab-comparison)
verified equivalent starting state, budget enforcement, sandbox release and
durable evaluation evidence for one governed model-only trial per arm.

- [ ] Qualify the one-call tool-enabled comparison on the live ThinkPixel stack with a bounded AR profile, a per-Run TG gateway receipt, and an approved tool that can update the trial Workspace. Verify denial of the second call, final Workspace digests, and durable XP evidence. See the [deployment preflight](docs/evidence/offline-v1.md#homelab-deployment-preflight).
- [ ] Qualify repeated trials on the live ThinkPixel stack.
- [ ] Correlate offline trials with normal runtime OTel traces.
- [ ] Define replay mode using recorded tool responses and return `REPLAY_DIVERGED` when a candidate leaves recorded interaction coverage.

---

## P1 — Deterministic evaluators

- [ ] Define deterministic evaluator interface.
- [ ] Support additional final-state assertions beyond exact expected JSON comparison.
- [ ] Support JSON/schema validation.
- [ ] Support tool-call assertions.
- [ ] Support budget/latency assertions.
- [ ] Record evaluator version/provenance.
- [ ] Store large evaluation artifacts in S3/RustFS.

---

## P1 — Model judge

- [ ] Define model-evaluator interface.
- [ ] Integrate published `EvaluatorDefinition` artifacts into judge execution.
- [ ] Run judge asynchronously.
- [ ] Mark judge traffic `execution.purpose=evaluation`.
- [ ] Exclude judge traffic from production experiment exposure by default.
- [ ] Create human-labelled calibration dataset.
- [ ] Report judge/human agreement.
- [ ] Report basic false-positive/false-negative counts.
- [ ] Preserve historical judge provenance.

---

## P1 — Shadow execution

- [ ] Define shadow execution API.
- [ ] Clone/copy eligible production inputs.
- [ ] Run candidate asynchronously.
- [ ] Suppress candidate user output.
- [ ] Define side-effect policy.
- [ ] Redirect writes to isolated sandbox by default.
- [ ] Emit `execution.purpose=shadow`.
- [ ] Record shadow cost.
- [ ] Record shadow latency.
- [ ] Record fallback/tool/guardrail behavior.
- [ ] Allow trace comparison serving vs shadow.
- [ ] Make clear in UI that shadow results are not causal user effects.

---

## P1 — Feedback

- [ ] Add thumbs-up/down API.
- [ ] Add numeric score API.
- [ ] Correlate feedback to trace.
- [ ] Correlate trace to assignment.
- [ ] Preserve feedback timestamp.
- [ ] Allow application-defined feedback dimensions.
- [ ] Report feedback response rate separately from conditional score.

---

## P1 — UI

- [ ] Experiments list.
- [ ] Experiment definition/immutable iteration view.
- [ ] Health panel: SRM / exposure coverage / metric freshness.
- [ ] Primary metric A/B result.
- [ ] Guardrail metrics.
- [ ] Operational cost/latency/error panel.
- [ ] Circuit-breaker state.
- [ ] Offline A/B comparison.
- [ ] Shadow comparison.
- [ ] Trace drill-down by experiment/variant/outcome.
- [ ] Assignment/exposure counts.
- [ ] Audit history.

---

## P2 — Content/payload storage

- [ ] Define `ContentBlock`.
- [ ] Define `ContextManifest`.
- [ ] Add content-addressed storage for repeated static context.
- [ ] Scope content identity to tenant/encryption domain.
- [ ] Avoid global cross-tenant deduplication.
- [ ] Store large prompt/tool/retrieval payloads in RustFS/S3.
- [ ] Keep object references/digests in hot analytical tables.
- [ ] Add configurable content-capture policy.
- [ ] Add PII/secret redaction hook.

---

## P2 — Enterprise hardening

- [ ] OIDC.
- [ ] RBAC.
- [ ] Service accounts.
- [ ] Scoped API keys.
- [ ] Audit log.
- [ ] Configurable retention.
- [ ] Expose remaining operator settings, including fixed CLI operation deadlines, through documented environment variables or a config file.
- [ ] Data deletion workflow.
- [ ] TLS defaults.
- [ ] Org/project/environment isolation tests.
- [ ] Quotas.
- [ ] Kubernetes manifests / Helm chart.
- [ ] Backup/restore docs.
- [ ] Observability for ThinkPixelXP itself.

---

## P2 — Reference ThinkPixel integrations

- [ ] ThinkPixelAR experiment context integration.
- [ ] ThinkPixelAR `workflow_instance` integration.
- [ ] ThinkPixelMEM exposure events.
- [ ] ThinkPixelMEM component/version metadata.
- [ ] ThinkPixelLLMGW model/token/cost/latency spans.
- [ ] ThinkPixelLLMGW realized model + fallback reporting.
- [ ] ThinkPixel Marketplace immutable artifact references.
- [ ] Marketplace evaluator artifact support.

---

## Later — deliberately deferred

- [ ] CUPED / pre-period variance reduction.
- [ ] Sequential inference.
- [ ] Persistent/global holdouts.
- [ ] Mutually exclusive experiment layers.
- [ ] Factorial experiments.
- [ ] Cluster-randomized estimators.
- [ ] Adaptive allocation / bandits.
- [ ] Automated ramps.
- [ ] Warehouse-native metric DSL.
- [ ] General snapshot/fork state virtualization.
- [ ] Evaluator ensemble governance.
- [ ] Automated evaluator drift alarms.
- [ ] Automated failure clustering.
- [ ] Multi-agent handover diagnostics.
- [ ] Counterfactual component contribution analysis.
- [ ] Full human annotation product.

---

## MVP release checklist

The MVP is not defined by services being deployed. It is defined by the following end-to-end path working:

- [ ] Run the documented onboarding and critical workflows against the application artifacts intended for production, using temporary external configuration and fixtures.
- [ ] Verify release candidates and final binaries and images exclude test/demo tooling and fixtures, including the synthetic A/A generator currently exposed by the source CLI.
- [ ] Pipeline A and B are immutable and reconstructable.
- [ ] Both pipelines run against the shared offline scenario suite at the published trial counts.
- [ ] B can run in shadow against production-like input without affecting users.
- [ ] Production subjects are assigned locally and deterministically.
- [ ] Long-running workflows retain pinned assignment.
- [ ] Assignment and exposure are recorded separately.
- [ ] Fallbacks retain original ITT assignment.
- [ ] Delayed outcomes can be ingested.
- [ ] Experiment evidence survives NATS redelivery without double counting.
- [ ] A/A qualification passes.
- [ ] SRM is enforced as a health gate.
- [ ] Binary and continuous fixed-horizon treatment estimates are reported.
- [ ] Resource circuit breakers can pause a pathological variant.
- [ ] Results can drill into correlated traces.
- [ ] Development environment runs with PostgreSQL + NATS JetStream + ClickHouse + RustFS + OpenTelemetry Collector.

When every item above is true, tag the first MVP.
