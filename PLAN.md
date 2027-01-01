# ThinkPixelXP — PLAN

## 1. Objective

Build the smallest experimentation and evaluation platform that can compare two complete AI pipelines offline, in shadow execution, and through randomized production traffic while preserving enough evidence to reconstruct and trust the result.

Prioritize the end-user experience within the platform's semantic, security, and reproducibility requirements. Deliver simple workflows with sensible defaults and brief, runnable onboarding before expanding scale or feature breadth.

The MVP is complete when the platform can answer:

```text
What exactly did we run?
What happened when we ran it?
Did assigning subjects to B improve the outcome we care about?
```

---

## 2. Architectural principles

### 2.1 Contract-first development

Infrastructure choices are replaceable. Historical experiment semantics are not.

The [v1 contract](contracts/v1/semantic.schema.json) provides schemas and structural
conformance tests for the following entities. Storage and runtime implementations
must enforce the accompanying [semantic rules](docs/contracts/semantics.md).

```text
PipelineManifest
Experiment
ExperimentVersion / Iteration
Variant
Subject
Assignment
Exposure
Outcome
Feedback
Evaluation
MetricDefinition
EvaluatorDefinition
WorkflowInstance
EventEnvelope
TraceCorrelation
ExecutionPurpose
```

### 2.2 Immutable treatment identity

Published variants resolve to immutable pipeline manifests.

Treatment-changing edits create a new experiment iteration.

Operational state such as `paused`, `running`, or traffic percentage can change without redefining treatment identity.

### 2.3 Local deterministic assignment

No synchronous control-plane lookup is required for a production decision.

The SDK evaluates assignment from a locally cached, versioned configuration snapshot.

Assignment behavior must be deterministic across SDK implementations. Hash input encoding, salt construction, bucket mapping, and ramp behavior must be specified precisely and validated with shared test vectors.

### 2.4 Assignment != exposure != realized treatment

The platform records all three separately.

The MVP uses Intent-to-Treat as the primary online estimator.

Exposure and realized treatment are retained for experiment health, diagnostics, and future triggered-analysis work.

### 2.5 Trace != experiment ledger

OpenTelemetry explains execution.

The ThinkPixelXP event ledger contains durable experiment evidence.

`trace_id` correlates systems but does not replace `event_id`, `assignment_id`, or subject identity.

### 2.6 Offline, shadow, and online share identity but not interpretation

The same `PipelineManifest`, evaluator definitions, trace conventions, and evidence schemas can be reused.

Their statistical meaning remains distinct.

---

## 3. MVP architecture

```mermaid
flowchart TD
    UI["UI / REST API"] --> CONTROL["Control Service<br/>Experiment Registry<br/>Pipeline Registry<br/>Dataset Registry<br/>Evaluator Registry<br/>Metric Registry<br/>Config Publisher"]
    CONTROL --> PG[(PostgreSQL)]
    PG -->|config snapshots| SDK["Decision SDK"]
    SDK --> APP["AI application"]

    APP --> AGENT[Agent]
    APP --> MEMORY[Memory]
    APP --> GATEWAY[Gateway]

    AGENT --> EVENTS["OTel + XP"]
    MEMORY --> EVENTS
    GATEWAY --> EVENTS

    EVENTS --> INGEST["Ingest / Collector"]
    INGEST --> NATS["NATS JetStream"]

    NATS --> CH[(ClickHouse)]
    NATS --> WORKERS[Workers]
    NATS --> S3["S3 API"]
    S3 --> RUSTFS["RustFS in development"]
```

Offline:

```mermaid
flowchart TD
    INPUTS["Dataset + PipelineManifest + Evaluators"] --> RUNNER["Offline Runner"]
    RUNNER --> ADAPTER["Environment Adapter"]
    ADAPTER --> SANDBOX["Resettable Sandbox"]
    SANDBOX --> PIPELINE["AI Pipeline"]
    PIPELINE --> EVENTS["OTel + XP events"]
```

---

## 4. Technology choices

### PostgreSQL

Use for control-plane metadata and strongly consistent configuration state.

Do not use PostgreSQL as the high-volume trace or evidence analytics engine.

### NATS JetStream

Use as the durable event backbone.

Why:

- decouples ingestion from analysis/evaluation consumers;
- supports durable streams and replay;
- allows independent worker scaling;
- maps naturally to at-least-once event processing;
- keeps the MVP operationally smaller than a heavier streaming stack.

Initial durable subjects:

```text
xp.assignment
xp.exposure
xp.outcome
xp.feedback
xp.evaluation
```

These logical channels now map to
`xp.v1.<hex-org>.<hex-project>.<hex-environment>.<kind>` in one retained stream per
scope. See the [transport contract](docs/contracts/event-backbone.md).

Consumers must be idempotent based on stable `event_id`.

Core NATS may be used for ephemeral notifications/config hints, but evidence that contributes to analysis must go through JetStream.

### ClickHouse

Use for:

- experiment facts;
- analysis-unit materializations;
- operational metrics;
- trace metadata;
- result queries;
- UI drill-down.

Raw experiment evidence remains reconstructable from the ledger/object-storage path.

### S3 abstraction

All blob/object use goes through a narrow S3 adapter.

Development backend: **RustFS**.

Production backend: any tested S3-compatible or AWS S3 deployment.

Do not depend on implementation-specific behavior unless promoted into an explicit platform requirement.

Initial required operations:

```text
PutObject
GetObject
HeadObject
DeleteObject
ListObjectsV2 / prefix listing
short-lived presigned GET (signed PUT has no current consumer and bypasses upload verification)
```

The initial scoped Go port, immutable S3 adapter, artifact resolver wiring and
RustFS development profile are implemented; see [the storage guide](docs/storage.md)
and [ADR 0010](docs/adr/0010-scoped-object-storage.md). Directory resolution remains
the default. Deletion requires an external retention/publication-coordination
lease and is disabled in service configuration. Production IAM/retention adapters,
multipart/streaming datasets and qualification of additional backends remain work;
the optional external S3 compatibility gate is available.

Potential uses:

```text
datasets
scenario fixtures
large trace payloads
evaluation artifacts
content-addressed blocks
```

### OpenTelemetry

Use standard trace/context propagation.

ThinkPixelXP adds only the attributes required to correlate execution with experimental evidence.

---

## 5. Delivery phases

## Phase 0 — semantic foundation

Goal: freeze the meanings that historical data will depend on.

Status: semantic contracts and deterministic assignment are specified and validated
across local Go, Python, and Node.js reference SDKs. Go is the primary integration
SDK. Phase 0 contract/reference deliverables are complete; deployed artifact
reconstruction and durable evidence remain later-phase integration work.

The semantic foundation is specified by [ADR 0001](docs/adr/0001-semantic-contracts.md),
the [v1 schemas](contracts/v1/semantic.schema.json), and the
[semantic specification](docs/contracts/semantics.md). Structural conformance runs
with `make verify`; stateful enforcement remains part of subsequent implementation.

The [assignment contract](docs/contracts/assignment.md),
[ADR 0002](docs/adr/0002-deterministic-assignment.md), and [SDK guide](docs/sdk.md)
define hashing, enrollment ramps, retained assignment facts, workflow pins, and
last-known-good snapshots. Shared vectors and lifecycle tests run against all three
implementations under `make verify`.

Exit criteria:

- schemas can express all examples in the article/blueprint;
- the same subject maps to the same treatment in every reference SDK;
- experiment history is reconstructable without mutable labels.

---

## Phase 1 — online decision core

Goal: make assignment trustworthy without adding a production dependency.

The local decision core and initial control plane are implemented. The Go 1.26.0
service provides PostgreSQL registries, immutable publication with scoped reference
and artifact checks, audited pause/resume/ramps, and transactional DecisionSnapshot
publication. The primary Go SDK adds authenticated HTTP polling, ETag refresh,
authenticated local bootstrap, and durable bbolt assignment/workflow retention.
Decide performs no network lookup. See [ADR 0003](docs/adr/0003-control-plane.md),
the [API contract](docs/contracts/control-plane.md), and [run guide](docs/control-plane.md).

The initial deployment uses explicit scoped service credentials and filesystem
artifact resolution behind replaceable ports. Provisioning credentials, database
roles, TLS, and retained artifacts remains operator setup. The bbolt adapter has
one owning process with concurrent local clients; other process layouts need an
application-owned local transactional adapter. Python/Node.js retain their existing
snapshot/store integration ports.

The initial Phase 2 ledger now reconciles/materializes the raw evidence backbone.
Integrations still must connect retained assignment facts to durable submission
without losing failures at the application boundary. The control plane registers
dataset metadata. Phase 4 owns snapshot creation and offline runner orchestration.

Exit criteria:

- production requests require no control-plane lookup;
- SDK works while control plane is unavailable;
- ramping does not rebucket already-enrolled subjects unintentionally.

---

## Phase 2 — durable experiment evidence

Goal: create the minimum event ledger needed for trustworthy analysis.

The NATS backbone is implemented: scoped durable streams, authenticated ingress,
bounded crash-safe spooling/retry, exact v1 dispatch, immutable identity checks,
durable consumer ACKs/quarantine, and raw out-of-order/delayed evidence retention.
See [ADR 0004](docs/adr/0004-event-backbone.md) and the
[run guide](docs/event-backbone.md). Local NATS is available through Compose.

Raw ingestion acceptance is not ledger approval. The implemented ledger reconciles
scoped publication/snapshot, assignment, workflow, purpose and measurement references;
retains pending/rejected facts; and atomically materializes provisional weight-one
subjects with trace/fallback provenance and exact event-time metric aggregation.
See [ADR 0005](docs/adr/0005-ledger-materialization.md), the
[ledger contract](docs/contracts/ledger.md), and [run guide](docs/ledger.md).

Initial Phase 2 reference deliverables are complete with bounded full-scope bbolt
reconciliation (10,000 facts / 64 MiB defaults). This is not production throughput
qualification. Single-owner adapters, runtime workflow documents, operator-managed
capacity/retention, and explicit application submission boundaries are documented;
production cluster/security verification and archival remain deployment work.

The initial Phase 3 statistics/health implementation consumes these generations,
but production finalization/watermark policy remains integration work. Do not
present provisional rows as finalized or decision-grade results.

Exit criteria:

- duplicate event delivery does not double-count;
- delayed outcomes can be attached after a trace has ended;
- loss of ClickHouse does not redefine experiment truth.

---

## Phase 3 — telemetry and analysis

Goal: run a conventional A/B experiment correctly before adding AI-specific sophistication.

The initial OpenTelemetry integration is implemented: opt-in primary Go span
attributes, separately versioned scoped internal context, workflow propagation,
default external HTTP stripping, optional evidence trace correlation, and a local
Collector validated through synthetic OTLP export. Ledger-backed trace lookup
preserves one unit through repeated/sampled-out spans. See
[ADR 0006](docs/adr/0006-opentelemetry.md), the
[contract](docs/contracts/telemetry.md), and [integration guide](docs/telemetry.md).
Applications still wire providers, authorized internal destinations and boundary
adapters. Production OTLP security/redaction and retained trace storage are not
provided by the development debug pipeline.

The initial ClickHouse analytical layer is implemented with versioned raw/fact,
weight-one unit, operational-counter, descriptive-health and selected trace-link
tables. An independent worker exports complete ledger generations from the NATS
consumer path; completion markers plus FINAL queries hide partial writes and
deduplicate retries. Scoped Go/CLI queries drill traces into original assignments.
See [ADR 0007](docs/adr/0007-clickhouse-analytics.md) and the
[analytical guide](docs/analytics.md). The initial single-server adapter deliberately
retains bounded full-scope reconciliation and complete-generation exports; it is
not the planned incremental/high-throughput implementation. Health counters do not
replace statistical gates, and selected evidence links are not full
OTel span storage. Production ACL/TLS deployment and retention remain operator work.

The initial fixed-horizon statistics core now selects weight-one production ITT
subjects, averages binary/continuous primary metrics, reports absolute differences
and 95% Newcombe/Welch intervals, and separates SRM/missingness/minimum-sample health
from the estimate. Versioned plans bind cohort/horizon and thresholds. Decision-grade
reporting additionally requires a trusted preregistration/evidence-closure adapter;
the local CLI supplies previews only. Synthetic A/A qualification uses the real Go
SDK and ledger. See [ADR 0008](docs/adr/0008-fixed-horizon-statistics.md), the
[statistics contract](docs/contracts/statistics.md) and [guide](docs/statistics.md).

Remaining deliverables:

- production immutable preregistration storage and authenticated closure/serving adapters;
- source completeness, lateness and correction/retraction policy for finalized results;
- incremental analytical reconciliation/export and production-throughput qualification;
- analytical generation retention/compaction and high-volume query pagination.

Operational circuit breakers are implemented separately from statistical stopping
(Phase 7 below). Initial S3 abstraction / RustFS development storage is implemented.
No statistics result grants lifecycle or Run authority.

Primary estimator: Intent-to-Treat.

Exit criteria:

- A/A experiments behave as expected;
- SRM invalidates decision-grade reporting;
- multiple spans/requests cannot accidentally become independent samples when the metric is user/workflow scoped.

---

## Phase 4 — offline evaluation

Goal: run complete pipeline variants against controlled scenarios.

Dataset registry and immutable scenario snapshots are available; see the
[dataset guide](docs/datasets.md) and [ADR 0011](docs/adr/0011-dataset-scenario-snapshots.md).
The bounded snapshot retains fixture bytes, input/expected data, per-trial caps,
trial counts and provenance. Publication uses the existing authenticated registry.
The [offline runner](docs/offline.md) runs each published pipeline against the
selected scenario at its published trial count and submits deterministic evidence
for each trial. The runtime adapter owns
Run authorization, isolation and pre-effect cap enforcement. The
[ThinkPixel adapter](docs/offline-thinkpixel.md) supports a single governed
turn per trial with zero tools or one tool invocation and a final Workspace
digest. The [live homelab comparison](docs/evidence/offline-v1.md#live-tool-enabled-repeated-comparison)
verified the tool-call cap and final-state evaluation across repeated trials.
The [operator workflow](docs/offline.md) includes evaluation-to-runtime trace
lookup and recorded response replay through the governed ThinkPixel adapter.
The [homelab trace check](docs/evidence/offline-v1.md#homelab-evaluation-to-trace-lookup)
matched both evaluation IDs to their retained AR execution-create spans.
The [governed replay check](docs/evidence/offline-v1.md#homelab-governed-recorded-playback)
verified one covered read and one uncovered call without live tool access.

Operators can [retain trial trajectory summaries](docs/offline.md#retrieve-retained-trajectory-summaries)
in scoped S3-compatible storage and retrieve each summary from its evaluation.

Exit criteria:

- A and B begin from equivalent controlled state;
- different valid trajectories can branch without fabricated tool responses;
- deterministic outcome checks can inspect final environment state.

---

## Phase 5 — model-based evaluation

Goal: add semantic evaluation without treating the judge as ground truth.

Use the existing evaluator registry and [offline judge worker](docs/judge.md)
for scoped asynchronous judgments with pinned model, prompt, rubric and output schema.

Operators can try and refine a local judge file on the same offline trial, then
publish it with pinned questions and branches. Published tree judgments retain
the decision path. Operators can calibrate their judges against labelled
examples for their own use case.

Exit criteria:

- every score can be traced to an evaluator version;
- a tree judgment shows the ordered answers and branches that produced its verdict;
- judge traffic cannot enter the production experiment being judged;
- a judge change cannot silently rewrite historical score meaning.

---

## Phase 6 — shadow execution

Goal: validate candidate runtime behavior on production-like inputs before user exposure.

The [stateless turn integration](docs/shadow.md) supports a pinned candidate,
async local dispatch, write denial through runtime isolation, and operator
lookup of both traces and the candidate's outcome, cost, and latency. The
[homelab comparison](docs/evidence/shadow-v1.md#ar-stop-investigation) verified
a completed candidate, confirmed compute release, and independent control
serving. The historical intermittent agentd STOP failure remains tracked in
[TODO.md](TODO.md#p1--shadow-execution).

The [session turn integration](docs/shadow.md#quick-start-for-one-session-turn)
can mirror an explicitly opted-in turn with one approved categorical fact from
the serving session's pre-turn state. The candidate uses a fresh isolated session.
The [homelab session qualification](docs/evidence/shadow-v1.md#homelab-session-turn)
exercised the session boundary with live governed runtimes and Jaeger.

The [workspace write integration](docs/shadow.md#quick-start-for-one-workspace-write)
links the candidate's approved isolated file and its before-and-after
digests from the comparison. The [homelab workspace qualification](docs/evidence/shadow-v1.md#homelab-scoped-workspace-write)
verified the SSD-backed write, serving-state isolation, trace, and compute release.

The [diagnostics quick start](docs/shadow.md#quick-start-for-one-candidate-fallback)
shows a candidate's model fallback, tool outcome, and guardrail decision with
its outcome, measured usage, and trace in one comparison. The
[browser comparison](docs/shadow.md#quick-start-for-the-browser-comparison)
shows both arms side by side and links each to its saved trace. The acceptance
workflow opens the same saved fallback comparison from the production serving
adapter running against disposable runtimes.

The [homelab fallback qualification](docs/evidence/shadow-v1.md#homelab-governed-fallback)
verified the approved alternate route under the original AG budget, measured
usage, separate traces, and compute release. The [governed tool qualification](docs/evidence/shadow-v1.md#homelab-governed-tool-and-guardrail-receipts)
verified a scoped, approved live read blocked by GR before provider dispatch.
The saved comparison and candidate trace show both receipts in order.

Exit criteria:

- shadow output cannot affect the user;
- shadow side effects cannot mutate production business state by default;
- candidate operational behavior is visible before online exposure.

---

## Phase 7 — operational guardrails

Goal: prevent agent failures that are economically or operationally harmful even when requests technically succeed.

The initial Go gate now implements cost/token/turn/tool limits per execution and
rolling-hour variant spend limits using conservative pre-effect reservations.
Bounded single-owner bbolt transactions retain budgets, idempotency receipts,
execution aborts, latched exposure pauses and ordered audit/outbox events. A runtime
context adapter supports cooperative cancellation; a scoped JetStream publisher
uses a separate operational stream. Resume requires an authenticated operator and
the current trip identity, and never resets budgets or aborted execution state.
Assignment/ITT and statistical stopping remain unchanged. See
[ADR 0009](docs/adr/0009-operational-circuit-breakers.md), the
[contract](docs/contracts/breakers.md) and [integration guide](docs/breakers.md).

The [protected serving lane](docs/breakers.md#quick-start-for-one-serving-cost-trip)
binds a production assignment and live runtime execution to one published
variant and its breaker policy. The serving acceptance verifies pre-dispatch
cost denial, runtime cancellation and operator lookup of the durable trip.

The [governed model lane](docs/breakers.md#governed-thinkpixel-lane) reserves
LLMGW's bounded model calls and cancels the exact AG Run if admission fails.
The [homelab qualification](docs/evidence/breakers-v1.md#homelab-governed-cost-trip)
verified the pre-dispatch retry denial, the AG cancellation, AR compute release,
and the operator's audit lookup.

The [shared-owner workflow](docs/breakers.md#quick-start-for-two-serving-workers-and-operator-resume)
withholds paused work across serving workers and allows the operator to resume
the exact trip after the ordered trip and pause events reach JetStream.
The [governed homelab qualification](docs/evidence/breakers-v1.md#homelab-shared-breaker-and-operator-resume)
verified the tagged image, cancellation and compute release, cross-worker pause,
operator resume, and ordered delivery to a scoped durable consumer.
Distributed reservation coordination, policy migration, retention, billing
reconciliation and remote process termination remain follow-up work.

Exit criteria:

- a pathological loop can be stopped before the experiment's statistical stopping point;
- circuit breakers are clearly separated from experiment conclusions.

---

## Phase 8 — product/UI and hardening

The [experiment overview](docs/experiments.md) lists experiments in the
authorized scope, labels the current iteration, and opens any published version
with its pipeline pins and matching operator-supplied statistics preview. The
view shows assignment balance, exposure coverage, and the provisional primary
metric effect and confidence interval. It also shows when XP computed the
preview and which ledger revision it used. The iteration's audit history shows
publication and traffic changes with the actor and time for each. The
[serving telemetry panel](docs/serving-latency.md)
shows completed and failed outcomes, failure rate, mean duration, and total
measured cost from retained runtime receipts attributed to the original
assignment for the selected iteration. Operators can open an arm's completed
or failed executions and follow links to recorded runtime spans. The
[offline comparison view](docs/offline.md#open-a-saved-comparison)
opens local saved runs and displays each trial pair's pipeline pins, status,
evaluator version, score, and links to the recorded runtime spans. The
[breaker status view](docs/breakers.md#check-circuit-breaker-status-in-the-browser)
shows the protected variant's pause state and latest trip on the breaker owner.
The iteration view reports observed guardrail coverage and opens trace links
from retained production exposures. The [shadow comparison](docs/shadow.md#quick-start-for-the-browser-comparison)
shows its saved arms and candidate diagnostics using the scoped inspection credential.

[Assigned stateless serving](docs/serving-latency.md#collect-from-an-assignment-bound-stateless-lane)
extends receipt collection beyond breaker owners while retaining the original
subject binding, assignment, and published iteration and variant. The
[Compose and Kubernetes quick starts](docs/container.md) provide a pinned-image
control-plane deployment. The local Compose stack includes PostgreSQL, NATS
with JetStream, ClickHouse, RustFS, and the OpenTelemetry Collector.

The [deployment qualification](docs/evidence/phase8-deployment.md) verified
organization, project, and environment isolation, authenticated registry
access, and restart persistence. The homelab Kubernetes check used SSD-backed
CSI volumes. Remaining enterprise hardening is tracked separately in
[TODO.md](TODO.md#p2--enterprise-hardening).

---

## 6. Deferred capabilities

Do not implement these until the MVP contracts and A/A behavior are stable:

```text
CUPED / pre-period variance reduction
sequential inference
persistent holdouts
experiment layers
cluster-randomized inference
adaptive allocation / bandits
warehouse-native metric DSL
general state-tree virtualization
automatic failure clustering
multi-agent component attribution
full human annotation workflow
automated experiment ramping
```

They should be considered when designing schemas, but not allowed to expand the MVP.

---

## 7. Scale and failure model

Target initial architecture: hundreds of application requests per second with potentially much larger telemetry amplification.

Failure rules:

```mermaid
flowchart LR
    CONTROL_DOWN["control API down"] --> CONTROL_EFFECT["serving continues from last valid config"]
    NATS_DOWN["NATS temporarily unavailable"] --> NATS_EFFECT["bounded local spool for high-integrity evidence"]
    CH_DOWN["ClickHouse down"] --> CH_EFFECT["analysis becomes stale; serving continues"]
    STORE_DOWN["RustFS/object store down"] --> STORE_EFFECT["large payload capture may degrade; assignment/serving continues"]
    EVAL_DOWN["evaluation workers down"] --> EVAL_EFFECT["evaluations queue; production serving continues"]
    OFFLINE_DOWN["offline runner down"] --> OFFLINE_EFFECT["offline evaluation stops; production serving continues"]
    STATS_DOWN["statistics unavailable"] --> STATS_EFFECT["no new decision-grade result; assignment continues"]
```

Assignment, exposure, outcome, feedback, and evaluation events have higher evidence-integrity requirements than optional diagnostic trace payloads.

---

## 8. Security and tenancy baseline

Bake these dimensions into persistent identities:

```text
organization_id
project_id
environment_id
```

MVP baseline:

- service identities/API keys;
- RBAC;
- audit events for experiment mutations;
- TLS in non-local deployments;
- configurable prompt/output capture;
- secret/PII redaction hooks;
- tenant-scoped object prefixes/buckets;
- no cross-tenant content-addressed deduplication by default.

---

## 9. Reference integrations

ThinkPixel is the first integration target, not a protocol requirement.

```text
ThinkPixelAR
    agent-runtime spans
    workflow_instance
    offline/evaluator execution

ThinkPixelMEM
    retrieval/memory exposure
    memory component identity

ThinkPixelLLMGW
    model identity
    tokens/cost/latency/fallbacks

ThinkPixel Marketplace
    immutable component/evaluator artifact references
```

Third-party frameworks must be able to participate through:

```text
Decision SDK / protocol
XP event schema
OpenTelemetry
PipelineManifest references
```

---

## 10. MVP acceptance test

Validate each user-facing slice early through its normal entry points. Run the
full acceptance workflow against the application artifacts intended for production
with temporary external configuration and fixtures. Follow the [execution and
verification rules](AGENTS.md#user-experience-and-application-execution).

Create two immutable support-agent pipelines.

Offline:

```text
500 scenarios
x A/B
x 3 trials
```

Measure task-state correctness, policy checks, judge score, cost, tool calls, and latency.

Shadow:

Run B on copied production inputs with side effects isolated.

Online:

```text
randomization unit: user
traffic: small manual ramp
allocation: 50/50
primary metric: task resolution
guardrails: cost, latency, errors
```

The MVP passes when ThinkPixelXP can:

- reproduce A and B from their manifests;
- preserve stable assignment;
- pin long-running workflows;
- record assignment separately from exposure;
- retain ITT assignment through fallbacks;
- ingest delayed outcomes;
- pass A/A and SRM checks;
- compute fixed-horizon treatment effects;
- stop pathological spend/loop behavior;
- show offline, shadow, and online evidence;
- drill from aggregate results into traces.

That is the first release worth trusting.
