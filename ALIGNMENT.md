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
future durable experiment ledger.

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
