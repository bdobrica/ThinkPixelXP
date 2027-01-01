# Schema compatibility and versioning

The initial wire release is `1.0.0`, identified by
`urn:thinkpixel:xp:contracts:1.0.0`. The file path `contracts/v1/` groups the major
version; `$id` and `schema_version` identify the exact release. Embedded definitions
inherit the version of their containing document/envelope. A fragment such as
`#/$defs/Assignment` identifies an embedded type, not another wire release.

Consumers MUST dispatch on the exact supported `schema_version` and reject or
quarantine unsupported versions without coercion. Objects are closed; unknown
fields and unknown enum values are invalid. Optional fields are omitted, not null.
Consequently even adding an optional field or enum member is not silently
compatible with an older strict reader.

- Patch releases may clarify prose or correct tooling without changing accepted
  instances or meaning.
- Minor releases may introduce explicitly negotiated optional capabilities in a
  new schema release. Readers must opt in; publishers retain the old format for
  old readers. Historical release schemas and fixtures remain available unchanged.
- Removing or renaming fields, adding required fields, changing types, identity,
  units, attribution, immutability, or historical interpretation requires a new
  major version and an explicit migration/dual-read plan. Architectural changes
  require a superseding ADR.

Schema release versions are distinct from entity versions and configuration
snapshot IDs. Every future wire-contract release must include old/new valid and
invalid fixtures, reader/writer compatibility tests, documentation, and any
migration instructions. Publish the fixtures as versioned conformance material
outside application release artifacts, including release candidates.
Never reinterpret stored evidence with a newer schema. A migration preserves its
source and provenance; it does not overwrite the original event.

This is the first published contract, so there is no earlier wire format to
migrate. `make verify` checks its schema and conformance fixtures. Future revisions
must run these historical fixtures against their original release as well.

DecisionSnapshot is a separate opt-in contract with its own `1.0.0` release and
`urn:thinkpixel:xp:assignment-snapshot:1.0.0` identity. Its schema references the
unchanged semantic `1.0.0` definitions. No semantic wire migration is required;
the [assignment contract](assignment.md) specifies algorithm compatibility.

Control-plane API 1.0.0 adds independently versioned DatasetMetadata and
OperationalChange definitions in `urn:thinkpixel:xp:control:1.0.0`. Its
[OpenAPI surface](../../contracts/control/v1/openapi.json) references the unchanged
semantic and assignment releases. The PostgreSQL migration creates new XP-owned
tables; it does not rewrite historical wire payloads. Existing SDK snapshot readers
remain compatible. The optional [experiment history read](control-plane.md#experiment-overview)
adds a GET operation to the experiments collection. Existing routes, schemas,
and stored documents retain their formats.
The [iteration audit read](control-plane.md#experiment-overview) adds a scoped
route that returns the existing `Audit` records for one published iteration.
It uses the original audit table and response shape.

[Serving latency receipts](serving-latency.md) add independently versioned
Receipt and Summary objects and scoped endpoints. PostgreSQL migration 002
adds an operational receipt table. Existing runtime receipts, assignment
snapshots, semantic evidence, and ClickHouse generations retain their formats.
The protected serving eligibility artifact has a separate schema and version.
Existing turn and reservation schemas retain their formats. The latency
adapter's opt-in 1.1.0 release adds measured serving cost to its receipt and
summary. The opt-in 1.2.0 release adds explicit runtime outcomes and outcome
counts. The opt-in 1.3.0 receipt adds optional runtime span IDs and a scoped
failure page. The receiver accepts all four receipt versions and defaults
to the 1.0.0 summary. Migrations 003 and 004 add nullable columns for cost
and outcome. The 1.3.0 receipt uses the existing JSON body, and all stored
receipt bodies retain their original versions. See the [upgrade order](serving-latency.md).
The scoped serving execution lookup adds its own 1.0.0 page response for
explicit completed and failed outcomes. The dedicated failure read retains
its 1.3.0 response and both reads use existing receipts. No migration is required.

Evidence ingestion API 1.0.0 and the scoped JetStream subject binding introduce no
new semantic payload fields. The [event OpenAPI](../../contracts/events/v1/openapi.json)
references the original EventEnvelope release unchanged. Previously documented
logical `xp.<kind>` channels had no deployed implementation here; their concrete
versioned scoped subjects are specified in the [transport contract](event-backbone.md).
Historical fixtures and SDK assignment contracts remain compatible. Raw records
and local identity indexes must survive future storage migrations without
rewriting original evidence.

Ledger projection and source-mapping artifacts each add an independent `1.0.0`
release under `contracts/ledger/v1/`. Their [contract](ledger.md) leaves semantic,
snapshot and transport releases unchanged. Raw inbox files need no migration;
projection files are separate, version-bound derived state. Continuous aggregates
use exact rational numerator/denominator strings, not a change to numeric evidence
payloads. Consumers must explicitly opt into this representation. Future
incremental/analytical adapters must preserve historical reference, event-time and
sample-weight meaning rather than reinterpret raw evidence.

Telemetry-context `1.0.0` is a separate opt-in release under
`contracts/telemetry/v1/`, with XP-owned span conventions and one bounded internal
HTTP header. Existing semantic evidence (including TraceCorrelation), snapshots
and ledger projections are unchanged and require no migration. Receivers dispatch
exactly on the context release, reject unknown fields and cannot use it as authority.
Historical fixtures run alongside telemetry writer/reader and invalid-release
tests. See the [telemetry contract](telemetry.md).

The analytical layer adds separate `_v1` ClickHouse tables and query-result release
`1.0.0`, specified by [DDL 001](../../analytics/clickhouse/migrations/001_analytics.sql)
and the [analytical contract](analytics.md). Existing ledger Fact/Unit and evidence
JSON are retained without schema migration or numeric reinterpretation. Additive
migration is explicit and idempotent; current generations require completion
markers and query-time deduplication. Rebuilds target a fresh analytical database
or preserve the original durable ledger revision lineage. No migration rewrites
raw evidence, workflow pins or original assignment decisions.

Analysis-plan and analysis-result `1.0.0` add separate closed schemas under
`contracts/statistics/v1/`; the [statistics contract](statistics.md) specifies their
semantics and trusted closure port. Historical semantic, assignment, ledger and
analytical releases are unchanged. No migration or historical event rewrite is
required. Readers reject unknown releases/fields, retain explicit control/candidate
ordering and distinguish estimate availability from decision-grade health.
The optional [control-plane preview read](control-plane.md#experiment-overview)
serves AnalysisResult 1.0.0 through a new scoped GET route. Existing endpoints,
schemas, and stored documents retain their formats.
The [iteration evidence page](control-plane.md#experiment-overview) is an
additive scoped read of the same ledger revision. It uses its own 1.0.0 schema;
primary analysis results, ledger projections and semantic events keep their
published formats.

Operational breaker Policy/Event `1.0.0` is an independent opt-in release under
`contracts/breakers/v1/`. Its [contract](breakers.md) and separate JetStream subjects
do not extend the closed semantic v1 event union or change snapshots/control APIs.
Historical evidence needs no migration and existing SDKs keep their assignment
behavior. Gate state is new authoritative operational state, not an analytical
projection; future policy/storage migration must preserve spend, pause and receipts.
The [protected serving release](breakers.md#protected-serving-lane) adds a separate
Turn envelope and Reservation schema. Runtime deployments opt into that envelope
explicitly. Existing turn and receipt versions, breaker policies and audit events
retain their wire formats.

The [governed model dispatch](breakers.md#governed-model-dispatch) adds a closed
`1.0.0` reservation between a dedicated gateway and the governed adapter.
The existing protected Turn and Reservation documents, AG Run API, AR execution
API and LLMGW budgeted model-key contract retain their versions.

The [shared serving owner and operator resume](breakers.md#shared-serving-owner)
add an opt-in protected media type for the existing stateless Input and a new
`Resume` definition and endpoint. Existing Turn, Reservation, Policy and Event
documents retain their wire formats. The same owner opens the existing stores.
Earlier serving deployments without worker or delivery configuration continue
to work with their existing credentials and routes.

The [owner's breaker status](breakers.md#protected-serving-lane) adds a `Status`
definition and read endpoint using the existing inspection credential. It
reads the existing store and includes the retained trip in its original Event
format. Existing audit, resume, reservation and worker routes retain their
formats and credentials.

The [object-storage adapter contract](storage.md) adds a versioned `v1/` physical
key layout without changing ArtifactReference, semantic evidence or API payloads.
Directory resolution remains the default; S3 is explicit opt-in. Migration copies
exact bytes into each authorized scope and verifies availability before switching;
digests and published references are not rewritten. A future key-layout change
requires an explicit compatible resolver/migration, not silent prefix reassignment.

Dataset/scenario `1.0.0` is a separate schema and snapshot media type under
`contracts/datasets/v1/`; see the [dataset contract](datasets.md). Existing
DatasetMetadata, ArtifactReference and control routes are unchanged. Old opaque
snapshots remain valid registry artifacts; new consumers reject incompatible media
types/releases. Adoption requires explicit preparation/publication of a new dataset
version, not rewriting old references, fixtures or evidence.

Offline comparison `1.0.0` introduces a separate [runner adapter wire release](offline.md)
under `contracts/offline/v1/`. It reads existing publication records and writes
unchanged v1 Evaluation envelopes with standalone offline targets. Existing
dataset, registry, and evidence readers require no migration. Runtime adapters
must opt into the exact supported trial and terminal release.

The [trial cost evaluator](offline.md#trial-cost-evaluator) selects a new
implementation and configuration through an explicit evaluator publication.
Existing evaluator artifacts, offline adapter releases, and evaluation
envelopes retain their existing formats and semantics.

[Timed offline trials](offline.md#timed-trial-receipts) opt into `1.3.0` run,
trial, and terminal documents. Adapters implementing earlier releases reject
the new trial before execution. Earlier runs continue to require their
original terminal schemas. The latency evaluator requires `1.3.0` and uses
the existing evaluation envelope.

[Trajectory summaries](offline.md#retained-trajectory-summaries) use their own
`1.0.0` document schema and existing `ArtifactReference` entries in v1 evaluations.
All supported offline adapter releases can produce the required measurements.
Retention is opt-in. The directory backend and historical evaluations without
summary references remain supported.

[Offline judge artifacts](judge.md) have a separate `1.0.0` schema. The judge
worker uses existing model evaluator definitions, scoped `ArtifactReference`
entries, and semantic v1 evaluation envelopes. Historical evidence and
deterministic evaluator versions require no migration. A change to an immutable
judge binding requires a new evaluator version.

The decision-tree binding opts into its own [judge file and path schemas](judge.md#operator-authored-decision-trees).
The retained path uses the existing artifact list in semantic v1 evidence.
Earlier single-question evaluator artifacts and results retain their formats.

[Shadow turns](shadow.md) use a separate `1.0.0` schema and a scoped local
comparison journal. This opt-in integration leaves semantic evidence, online
assignment, and offline request and receipt releases unchanged.

[Shadow workspace writes](shadow.md#workspace-writes) opt in to 1.1.0 for the
candidate Turn and Receipt and the saved Comparison. The control continues
to use 1.0.0, including in the session envelope. Dispatch uses the configured
release and requires a matching receipt. Earlier comparison records retain
their original format in the same journal. Operators reading a workspace
comparison must support 1.1.0. No data migration is required.

The [governed fallback adapter](shadow.md#candidate-diagnostics) maps a
versioned AR terminal model observation into the existing 1.2.0 shadow
Receipt and Comparison. Earlier adapter profiles retain their wire formats.
The gateway reservation migration must run before enabling its 1.2.0
fallback budget keys.
