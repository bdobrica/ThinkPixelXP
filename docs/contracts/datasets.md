# Dataset and scenario contract 1.0.0

The [JSON Schema](../../contracts/datasets/v1/dataset.schema.json) defines separate
`Scenario`, `Draft` and `Snapshot` shapes. [ADR 0011](../adr/0011-dataset-scenario-snapshots.md)
defines the initial self-contained retention approach. MUST/MUST NOT are normative.

## Identity and provenance

Every scenario and dataset MUST carry the same independently authorized scope.
A snapshot contains 1–1000 scenarios, each with a unique `scenario_id`; it cannot
include two versions of the same scenario ID. Published dataset versions remain
immutable and monotonically increasing through the existing control registry.
Scenario IDs/versions are author-supplied lineage; there is no global scenario
registry enforcing version history. Exact run input identity is scope + snapshot
digest + scenario ID. Names and provenance never replace that identity.

Dataset and scenario provenance each require source kind (`synthetic`, `curated`,
or `redacted`), source ID/revision, preparing actor ID and UTC preparation time.
These are assertions, not proof of authentication, consent or successful redaction.
Publishers MUST review input, expected data and fixtures to exclude personal data,
credentials, signed URLs and long-lived secrets. The schema cannot detect arbitrary
sensitive strings. Source IDs must be opaque non-personal identifiers, not URLs.

## Scenario fields

| Field | Meaning |
| --- | --- |
| `input` | JSON object supplied as controlled task input; nested JSON values allowed. |
| `initial_state` | Exact-byte SHA-256 ArtifactReference for self-contained fixture data. |
| `expected_state` | Expected final-state data for a separately selected evaluator. |
| `expected_outcomes` | Expected outcome data, not emitted measurement evidence or executable assertions. |
| `max_turns`, `max_tool_calls` | Nonnegative integer caps per variant/trial, at most 1,000,000. Zero forbids the resource. |
| `max_cost` | Explicit three-uppercase-letter currency label and nonnegative integer `micros` (millionths), at most 9,007,199,254,740,991. No floats/conversions. |
| `trial_count` | 1–1000 trials per scenario **per pipeline variant**, not extra randomized production subjects. |

A runner MUST enforce these caps independently of, and no less strictly
than, runtime/governance/resource restrictions. The fields neither allocate funds
nor expand Run authority. Expected objects have no implicit query/evaluation DSL.
Empty expected objects express no expected values; they do not mean a successful
evaluation. Missing fields are invalid, not defaults. No runner/evaluator executes
as a consequence of creating or loading a snapshot.

## Snapshot preparation and retention

`datasets.Service.Create` takes a validated Draft and a trusted scope-bound blob
port. It resolves initial-state references only by digest in `artifacts`, verifies
exact bytes and embeds them as canonical padded base64 entries in `fixtures`.
It removes optional locator hints without fetching them. Every required fixture
appears exactly once; missing, duplicate, extra or corrupt entries are invalid.
Embedded fixtures MUST be complete data, not external dependency fetch directives.
Dependencies inside opaque payloads are not traversed or claimed as retained.

The builder sorts scenarios by ID and fixtures by digest for repeatable Go
preparation. JSON payload representation is normalized by the existing validator;
fixture bytes are never normalized. Cross-language canonical JSON hashing is not
specified: identity is SHA-256 of the exact uploaded snapshot bytes. Readers hash
before parsing, enforce strict JSON/release/scope checks and validate the entire
fixture closure. Persisted snapshots MUST NOT contain fixture locators.

The draft and resulting snapshot each have a 1 MiB bound. Fixture base64 and JSON
overhead count toward the bound. Preparation may conservatively reject a large
whitespace-heavy draft; compact it before retrying. The blob adapter itself must
bound reads (the supplied S3 adapter does). No streaming, multipart or lazy network
fixture resolution is implemented.

The snapshot is stored as one immutable artifact with media type
`application/vnd.thinkpixel.xp.dataset+json;version=1.0.0`. Verified readback precedes
returning existing `DatasetMetadata` bytes. Its proposed `published_at` is the
draft's `created_at`, a stable author-supplied timestamp, not proof of publication.
Publish metadata separately through the authenticated control API. Creation does
not freeze a registry version; that happens only on successful publication.

`Load` accepts trusted published metadata, validates scope/dataset ID/version/name
against the snapshot, and requires only the snapshot object. It does not need the
original fixture objects. Its returned data is a fresh decoded copy, not authority
to mutate a published dataset. Creating again requires the source fixture bytes;
loading an already published snapshot does not. Repeated preparation with unchanged
input/fixtures yields the same artifact; failed writes/readback produce no metadata.

The snapshot and its backups MUST remain retained while referenced by offline runs
or historical evidence. Default storage cannot delete; retention workers must treat
the published snapshot as a live reference under the [storage policy](storage.md).
Embedding fixtures retains their bytes with the snapshot without separate live
reference leases. This is not a new retention-worker implementation, backup system,
or guarantee that an administrator cannot erase data. Pipeline/model artifacts and
trial results remain separate retained evidence, not part of this dataset bundle.

The [offline comparison runner](offline.md) consumes one selected scenario.
A `1.1.0` run uses the published `trial_count` for each variant with fresh
runtime state at each index. A `1.0.0` run executes trial index zero per variant.

## Compatibility

No control API, semantic envelope, assignment, or historical DatasetMetadata schema
changes. The registry still accepts opaque snapshot artifacts and verifies bytes,
not scenario contents. New offline consumers MUST reject unsupported snapshot media
types/releases rather than reinterpret old artifacts. Existing old-format datasets
can be explicitly rebuilt and published as new versions; no silent migration.
