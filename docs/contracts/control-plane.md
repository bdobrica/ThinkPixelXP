# Control plane 1.0.0

The [OpenAPI document](../../contracts/control/v1/openapi.json) defines the HTTP
surface. [DatasetMetadata and OperationalChange](../../contracts/control/v1/control.schema.json)
are new opt-in contracts. Existing semantic documents and DecisionSnapshot 1.0.0
are unchanged. MUST and MUST NOT are normative.

## Scope and access

All routes start with
`/v1/organizations/{organization_id}/projects/{project_id}/environments/{environment_id}`.
The caller MUST be independently authorized for that exact scope and read/write
action. The supplied bearer token is checked before calling the service or
repository. Actor IDs in audit records come from that authorization result, never
from the request body. The initial credential adapter grants read or read/write
access to a single explicit scope per service credential; enterprise identity
providers and finer roles remain replaceable integrations.

The executable requires TLS unless explicitly configured to bind HTTP to a
loopback IP for development. Credentials are loaded from an external protected
file. No credentials, artifact bytes, or request bodies are logged or included in
errors or audit records. Scope creation provisions organization/project/environment
identity only and does not grant Run authority or membership in other components.

## Registry and operations

| Method and suffix | Meaning |
| --- | --- |
| PUT (scope root) | Create scope and its initial empty snapshot; repeat is a no-op. |
| POST `/experiments` | Create the stable Experiment record. |
| POST `/pipelines`, `/metrics`, `/evaluators` | Publish an immutable versioned definition. |
| POST `/iterations` | Publish an ExperimentVersion and select it as current, paused at zero traffic. |
| POST `/datasets` | Publish immutable metadata pointing to a digest-verified dataset snapshot. |
| GET `/experiments` | List experiments, current iteration, and published iteration history in the scope. |
| GET `/experiments/{id}` | Read the experiment record. |
| GET `/{collection}/{id}/{version}` | Read a published pipeline, metric, evaluator, dataset, or iteration. |
| PUT `/experiments/{id}/state` | Pause/resume/ramp the explicitly named active iteration. |
| GET `/iterations/{id}/{version}/preview` | Read a configured analysis preview for that exact published iteration. |
| GET `/iterations/{id}/{version}/evidence?after={event_id}` | Read descriptive guardrail coverage and retained exposure trace references for the preview iteration. |
| GET `/iterations/{id}/{version}/audit` | Read publication and operational audit records for the exact published iteration. |
| GET `/snapshot` | Read the current DecisionSnapshot. |
| GET `/snapshots/{snapshot_id}` | Read an immutable historical snapshot. |
| GET `/audit` | Read ordered scope-local audit records. |

For example, a state update is:

```json
{"schema_version":"1.0.0","experiment_version":1,"state":"running","traffic_basis_points":1000}
```

The expected `experiment_version` MUST equal the active iteration; otherwise the
operation returns 409. This prevents an action prepared for an old treatment from
resuming a newly published one. State and enrollment percentage are independent
of the immutable allocation weights. Identical state updates do not create a new
snapshot or audit record. Each distinct update is audited and increments the
scope's snapshot revision atomically. Concurrent writes within a scope serialize;
the last committed valid operational update wins. An empty new scope starts at
revision 1. Snapshot revision exhaustion is an error, never wraparound.

Publication validates the exact supported JSON Schema with date-time and pattern
checks, then enforces same-scope published references, unique component and variant
IDs, allocation totals, metric source/evaluator bindings, and metric/randomization
unit agreement. Dataset metadata contains an immutable snapshot artifact reference;
scenario structure and offline dataset execution are outside this API.

Every artifact reference is resolved through the scoped adapter and hashed over
its exact bytes. The initial resolver ignores locator hints and reads digest-named
files in trusted scope directories, using a scope-rooted filesystem handle.
Verification is bounded to 16 MiB per artifact; deployments needing larger
artifacts require an explicit adapter/service limit change. Locators are not
authorization and are never fetched as arbitrary URLs. Publishers remain
responsible for artifact retention, pinned upstream model revisions, and excluding
secrets/personal payloads from published definitions. Verification does not inspect
or execute artifact contents.

Published versions cannot be changed or deleted through this API. New versions
must increase monotonically; exact retries of existing content are no-ops, including
after an artifact-backend outage. Conflicting content returns 409. JSON member
ordering and integer spellings such as `1`/`1.0` are not different document meanings;
values are normalized without rounding large integers. Duplicate JSON members and
unpaired Unicode surrogate escapes are rejected before normalization. The service rechecks
publication under the scoped transaction lock after artifact verification.

New iterations always start paused with zero enrollment. Existing retained workflow
pins still reference their original iteration; activating a new iteration does
not rewrite them. The SDK's operational gate controls whether it returns an
assignment; actual execution and exposure still require application authorization.

There is no draft-editing API or experiment metadata-update API in this initial
release. Prepare definitions locally and POST the final published record. The
baseline semantic contract permits mutable experiment display metadata, but does
not require an editing endpoint. Audit reads are initially unpaginated.

## Experiment overview

The same-origin browser at `/experiments` loads the experiment list once per
scope lookup. The scoped list API returns experiment IDs and names ordered by
ASCII ID, published iteration numbers in descending order, and the current
iteration from authoritative operational state. For an experiment without
published iterations, the history is empty and `current_version` is omitted.
An existing scope without experiments returns an empty list. The response is
unpaginated and uses `Cache-Control: no-store`.

Selecting an iteration uses the scope-authorized GET routes for its immutable
definition and optional preview. The preview route
returns the existing [AnalysisResult 1.0.0](../../contracts/statistics/v1/result.schema.json)
payload. The operator supplies a trusted plan and complete ledger projection
at process startup. XP runs the same analyzer as the CLI without a closure
source. Reads require a matching scope, iteration ID, and version, plus an
exact match between the retained and published iteration documents. A missing
iteration or preview returns 404. A different retained definition returns 409.
Preview responses contain aggregate counts for the plan's enrollment population.
The browser receives no subject-level projection data.

The [iteration evidence page](../../contracts/control/v1/iteration-evidence.schema.json)
uses the same credential, published-iteration match, and retained ledger
revision as the preview. It sends `Cache-Control: no-store`. Guardrail rows
identify each pinned metric version and arm. `assigned` counts weight-one
assignments retained for that iteration, and `observed` counts those with a
measured value for the pin. The exact `observed_mean` excludes imputed and
missing values. Binary means are fractions of observed subjects with a true
value. These descriptive rows cover the retained iteration and do not apply
the primary analysis plan's cohort or statistical health checks.

The exposure section lists validated production exposures attached to those
retained assignments that carry trace IDs. It returns event, execution, and
variant IDs with the original trace correlation. Neither subject identities
nor event payloads are returned. The page has at most 50 exposure rows in
event ID order. Pass `next_after` as `after` for the next page. A scope without
a configured matching preview returns 404.

The iteration audit route reads the same immutable `Audit` records as the
scope-wide route. It returns `iterations.publish`, `experiment.resume`,
`experiment.pause`, and `experiment.ramp` for the selected experiment ID and
iteration version in commit order. The response is unpaginated and uses
`Cache-Control: no-store`. An unknown iteration returns 404. The view shows
the recorded actor ID and UTC timestamp for each event.

## Transactions and storage

The [initial migration](../../controlplane/postgres/migrations/001_control.sql)
creates separate tables for identities, experiments, pipeline manifests, metric
definitions, evaluator definitions, datasets, and experiment iterations, plus
operational state, retained snapshots, and audits. Scope keys are included in
primary/foreign keys and every repository query. JSONB stores definition content;
snapshots retain exact response bytes for stable strong ETags.

Writers lock the environment row. The new iteration, active state, snapshot, and
audit record MUST commit together or all roll back. Immutable table triggers reject
UPDATE/DELETE. Readers use a consistent transaction snapshot. Registry reads never
use another ThinkPixel component's database. The migration command is idempotent,
transactional, and separately invoked; serving does not run migrations implicitly.
Use a migration owner separate from the runtime role. A database owner/superuser
can bypass controls and is outside the runtime trust boundary.

## Distribution and compatibility

Snapshot responses carry `ETag: "sha256:<hex>"`, calculated over exact response
bytes. An exact matching `If-None-Match` returns 304 with that ETag and no body.
ETags are content identity, not authentication. All SDKs can consume the existing
snapshot wire format; the supplied HTTP/cache/durable-store integration targets Go.

The Go poller authenticates each fetch through an external token provider, rejects
redirects, enforces HTTPS (except explicit loopback tests/development), bounds
response size, validates the ETag, and passes bytes to the scope-bound SDK. Fetch,
validation, or authentication failure preserves last-known-good state. Polling runs
outside Decide and is cancellation-aware.

The disk cache stores a versioned envelope whose HMAC binds source endpoint and
snapshot bytes. A caller-provided key of at least 32 bytes is held outside the
cache and untrusted agent state. Bootstrap verifies the HMAC and SDK contract
before installing cached state; it performs no HTTP request. Cache failure after
an accepted fetch leaves the new in-memory state available, returns an error,
and does not advance the polling ETag until persistence succeeds. Restart may
therefore use the earlier persisted valid snapshot. HMAC detects modification,
not rollback to an older authentic cache by an administrator; offline cache
freshness is not authorization or proof that a pause has not occurred.

The bbolt adapter retains facts, IDs, and workflow pins in one local transaction.
It survives process restart and supports concurrent clients in one process.
One process owns each database handle/file; separate processes need another local
transactional adapter or explicit application sharding. The store is not the event
ledger, and publishing those facts to the future ledger remains separate work.

The new API/schema version is independent of semantic and assignment versions.
Unsupported versions are rejected. Historical semantic schemas/fixtures remain
unchanged, and no migration of their wire payloads is needed. The
[compatibility policy](compatibility.md) applies to future API releases.
