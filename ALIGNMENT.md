# ThinkPixelXP component boundary

ThinkPixelXP owns experiment and measurement definitions, assignment evidence,
evaluation evidence, and experiment analysis. Its versioned integration surface is
the [v1 schema](contracts/v1/semantic.schema.json) and
[semantic specification](docs/contracts/semantics.md).

The [assignment contract](docs/contracts/assignment.md) adds versioned operational
snapshots and local Go, Python, and Node.js SDKs. Go is the primary reference
integration. Snapshot loading, immutable eligibility evaluation, and atomic
assignment retention use explicit adapters. Decision calls make no remote lookup;
durable workflow retention belongs to the application/runtime's local store
integration. The provided memory store is not an authoritative experiment ledger.

The [control-plane API](docs/contracts/control-plane.md) owns XP's PostgreSQL
registries, scoped reference validation, publication, operational state, and audit.
Snapshot distribution authenticates callers through an explicit authorization port.
Artifact resolution is scoped and digest-verified behind an adapter; it does not
adopt Marketplace distribution responsibilities. Go polling and local durable
storage adapters keep credentials outside agent state and keep remote database
access off the decision path. Local caches and retained facts do not replace the
durable raw evidence ledger.

The [event backbone](docs/contracts/event-backbone.md) carries unchanged v1
envelopes through scoped JetStream subjects. Ingress authorization is independent
of payload scope/producer fields. Durable outbox, publisher and atomic inbox ports
keep NATS and local storage replaceable. Raw inbox records preserve unresolved
references and are not analysis-approved materializations. Only trusted ingress
identities publish directly; runtime clients do not receive cross-scope JetStream
management or pull authority. Single-owner identity stores do not imply shared
multi-process uniqueness. Assignment retention and event enqueue are separate
transactions unless an integration supplies a combined adapter; remote calls remain
off Decide's path. XP evidence and its transport acknowledgements grant no Run
authority and do not absorb runtime, gateway, memory or artifact responsibilities.

The [ledger reconciler](docs/contracts/ledger.md) validates retained evidence and
produces versioned, rebuildable analysis-unit projections behind source, registry,
artifact and transactional storage ports. The initial control adapter reads only
XP-owned publications through the service API; runtime workflows arrive as public
WorkflowInstance wire records through a separately scoped adapter. XP never creates
runtime pins from evidence or imports runtime implementation types. Missing
references cannot be replaced with inferred identities. Cached immutable references
are replay inputs, not new publication authority. Projections preserve assigned
treatment through fallback and keep one weight per randomized subject; neither
validation nor a metric value grants Run authority or statistical approval.

The opt-in [telemetry contract](docs/contracts/telemetry.md) adds scoped diagnostic
attributes and an explicitly internal versioned propagation header. It grants no
assignment, workflow or execution authority. Integrations authenticate scope and
destination outside metadata and strip internal context at third-party boundaries.
The Go HTTP boundary removes XP context, baggage and tracestate by default;
non-HTTP clients need equivalent adapter-owned controls. Collector data remains
optional diagnostics; neither sampling nor export success gates durable evidence.

The [analytical adapter](docs/contracts/analytics.md) exports committed ledger
generations into XP-owned ClickHouse tables behind replaceable sink/query ports.
It does not read other components' databases or use traces as population evidence.
Scoped queries read one completed, deduplicated generation; health counters are
provisional evidence quality, not statistical or Run approval. Independent export
failure leaves raw NATS custody and local reconciliation intact. Database credentials,
scope ACLs, migration authority and retention remain operator-owned boundaries.

The [statistics contract](docs/contracts/statistics.md) consumes one trusted scoped
ledger generation and separates fixed-horizon treatment estimates from experiment
health. A replaceable closure adapter attests immutable plan registration and
evidence completeness; neither a trace, derived table nor wall clock supplies that
authority. The preview CLI and the scope-authorized [experiment overview](docs/experiments.md)
compute previews from trusted ledger exports under the same evidence-closure
rules. Statistical decision-grade status is not lifecycle, governance or Run
authorization and never stops traffic.

The [operational breaker contract](docs/contracts/breakers.md) adds an opt-in,
deny-only exposure gate with one durable reservation/pause authority per scoped
variant and explicit operator resume. Runtime adapters verify assignment ownership,
bound and cancel execution, and independently enforce Run authorization. Operational
events use a separate scoped stream, not statistical evidence. Neither delivery
nor a resume grants execution authority or changes assignment/pipeline identity.
The [protected serving lane](docs/contracts/breakers.md#protected-serving-lane)
retains a production assignment for its credential-bound subject and authorizes
reservations against that active execution. The runtime calls XP before effects
and owns the enforcement of conservative bounds and execution cancellation.
Protected serving workers route to one XP owner using a subject-bound serving
credential. XP's read-only audit exposes the persisted trip and pause. A separate
operator credential resumes the current trip after scoped JetStream delivery.
Runtime callbacks and cooperative cancellation stay on the owner.
For [serving telemetry](docs/contracts/serving-latency.md), the owner can publish
validated runtime outcomes, duration, measured cost, and optional runtime span
correlation with the original retained assignment and immutable iteration pins.
The [assignment-bound stateless lane](docs/adr/0023-assignment-bound-stateless-serving.md)
also publishes these receipts for its subject-bound assignment and verified
runtime response. Pipelines with a JSON guardrail artifact use the protected owner.
XP retains scoped diagnostic receipts and serves per-arm aggregates and execution
details by outcome through its control plane. The runtime owns measurement and
authorization, and the trace backend owns span storage and access. These receipts
sit outside the statistical evidence ledger.

The [object-storage contract](docs/contracts/storage.md) adds tenant-scoped,
content-addressed S3 access behind a replaceable Go port. Artifact locators remain
non-authoritative; uploads and reads verify exact-byte digests. Backend credentials
and scoped IAM stay operator-owned, signed GETs are short-lived bearer secrets,
and deletion requires a trusted retention lease coordinated with publication.
Default services cannot delete. No raw inbox or operational state is transferred
to object storage, and no network operation is added to deterministic assignment.

The [dataset/scenario contract](docs/contracts/datasets.md) adds scoped immutable
offline inputs with embedded verified fixture bytes. The existing registry owns
publication; blob storage is not a dataset registry. Provenance and resource caps
are data, not caller authentication or Run authority. Environment interpretation,
trial execution and cap enforcement remain runtime/runner adapter responsibilities.

The [offline runner contract](docs/contracts/offline.md) adds a versioned trial
request and terminal receipt behind a replaceable runtime adapter. XP reads
scoped published inputs, schedules each arm at the scenario's published trial
count in a repeated run, and records standalone evidence for each confirmed trial
using the published evaluator. The runtime adapter
independently authorizes execution, prepares fresh isolated state, enforces caps
before effects, and owns teardown. Offline trials create no online assignments
and do not add a remote operation to SDK decisions.

For replay, XP verifies the scoped immutable recording and retains its reference
in evaluation evidence. A replay-capable runtime owns tool routing, authorized
playback, and divergence detection. Access to a recording grants no Run or
tool authority. The adapter can return the normal runtime execution trace for
an evaluation; trace correlation is diagnostic and independent of custody.

For [timed trials](docs/contracts/offline.md#timed-trial-receipts), the runtime
measures pipeline execution and reports duration in its versioned terminal
receipt. XP validates that receipt and uses the published threshold for scoring.

For [retained trajectory summaries](docs/contracts/offline.md#retained-trajectory-summaries),
XP projects bounded execution metadata from verified terminal receipts. It keeps
the exact bytes in scoped artifact storage and references their digest from
evaluation evidence. Runtime traces and detailed execution payloads stay under
runtime custody.

The [asynchronous judge contract](docs/contracts/judge.md) pins a published
evaluator and creates standalone evaluation evidence for a completed offline
target. The optional Jev adapter maps one binary rubric onto a dedicated,
operator-authorized evaluation endpoint. It owns neither Run admission nor
platform provider routing. Judge work carries evaluation trace purpose and
creates no production assignments or exposures.

The [decision-tree binding](docs/contracts/judge.md#operator-authored-decision-trees)
lets the operator try a local judge file and publish it through the same
registry. XP owns the branching and retains a scoped decision path. Jev only
answers the question at each visited check.

The [ThinkPixel adapter](docs/offline-thinkpixel.md) uses public AG and AR APIs
for one turn under a separately admitted Run. LLMGW authorizes each provider
request against the bounded execution key. A tool-enabled binding requires TG
to enforce one logical invocation under AG authority. AR authenticates
Workspace initialization, reads usage from the gateways, observes the final
Workspace file digest for tool-enabled bindings, and confirms compute release.
For governed replay, XP declares only the verified recording digest in the AR
execution request. TG loads the paired artifact from operator configuration
and owns playback under the existing tool authorization. AR verifies the
Run-bound receipt and XP uses that execution evidence to score or record
divergence.

The [shadow turn contract](docs/contracts/shadow.md) lets a serving integration
mirror an explicitly eligible stateless input to a pinned candidate in the
background. XP owns the scheduling and scoped operational comparison. Each
runtime owns admission, effect policy, cost, duration and the execution span.
The candidate uses its own credential and isolated deny-effects profile. The
serving reply comes from the control, and shadow results stay outside online
assignment and exposure.

For an [opt-in session turn](docs/contracts/shadow.md#session-turns), the
serving application authorizes and executes the control in its own session.
It can export one approved pre-turn fact for an eligible input. XP checks the
configured allowlist and passes the fact by value to the isolated candidate.
The source session identity and storage stay outside the candidate runtime.

The [governed stateless serving integration](docs/shadow.md#use-governed-thinkpixel-serving)
maps each turn to an approved agent version, a separate AG Run, and a fresh AR
Session initialized from a pinned artifact. Both arms default to AR's zero-tool
budget profile. The candidate runs in an isolated deployment without access
to serving state. AR owns the execution lifecycle and its measured usage.
The adapter links its purpose-marked turn span to the normal AR
execution-create span through W3C propagation.

With the optional [workspace write binding](docs/contracts/shadow.md#workspace-writes),
AR initializes and observes one approved file in the candidate's isolated
Workspace and confirms compute release. XP retains the candidate's scoped
Workspace locator and before-and-after digests with its outcome and trace.
AR and the storage operator own access to the file. The serving runtime owns
all serving-state updates.

With [candidate diagnostics](docs/contracts/shadow.md#candidate-diagnostics),
XP saves bounded fallback, tool, and guardrail events from the candidate's
terminal receipt. The runtime and its governed dependencies own routing,
tool authorization, and guardrail enforcement. XP binds the evidence to the
saved execution and its trace.

The governed shadow adapter accepts the candidate's authenticated AR terminal
fallback receipt for its published route pair. AR retires the execution key
and verifies the gateway's measured evidence within the AG budget. LLMGW
selects the approved alternate before dispatch.

For [governed tool diagnostics](docs/contracts/shadow.md#candidate-diagnostics),
TG enforces the AG tool grant and the pinned GR decision before credential
lookup, then supplies the closed slot's terminal receipt to AR. XP verifies
AR's terminal evidence for the same Run and publishes deployment-approved
aliases in the shadow comparison.

The [governed cost breaker](docs/contracts/breakers.md#governed-model-dispatch)
binds an XP-assigned turn to an AG Run and AR Execution. LLMGW reserves the
pinned Responses route's bounded usage with XP before dispatch. AG authorizes
and cancels the Run, AR enforces execution and owns compute release, and LLMGW
retains its own lifetime authorization and provider credentials.

Agent execution and Run authorization remain with the runtime; memory/retrieval
remain with the memory service; provider routing and credentials remain with the
gateway; artifact distribution remains with replaceable artifact resolvers.
ThinkPixelAR, ThinkPixelMEM, ThinkPixelLLMGW, and Marketplace are reference
integrations, not required protocol participants.

Integrations exchange scoped IDs, immutable artifact references, evidence events,
and optional trace correlation through public contracts. They do not read another
component's database or import its internal types. Workflow IDs originate with
the application/runtime and are carried unchanged by XP.

Assignment, manifests, evaluation scores, guardrails, and experiment context do
not grant or expand Run authority. Runtime authorization still applies to every
execution and side effect. Credentials stay outside manifests and evidence.
Artifact locators do not authorize retrieval; adapters enforce caller scope and
verify bytes against digests. Scope fields are routing/identity data, not proof of
authorization. Caches, traces, indexes, and analytical projections do not override
the experiment ledger. Tenant-scoped references never authorize cross-tenant
artifact deduplication or access.
