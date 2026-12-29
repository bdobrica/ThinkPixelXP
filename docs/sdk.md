# Local decision SDKs

Go is the primary reference SDK for ThinkPixel integrations. Python and Node.js
implement the same [assignment contract](contracts/assignment.md) independently.
The core decision engines use standard libraries only and perform no network I/O
in `decide`. Optional Go adapters now provide authenticated snapshot polling and
durable local retention; see the [control-plane integration guide](control-plane.md).
They return v1 Assignment payloads; applications own event publication, actual
exposure, pipeline execution, and Run authorization.

The optional Go [OpenTelemetry adapter](telemetry.md) annotates execution spans,
propagates scoped internal context and strips metadata at third-party HTTP
boundaries. It does not change Decide, install global providers or emit evidence.

## Go

The repository is a Go module (`thinkpixelxp`); the package is
`thinkpixelxp/sdk/go/assignment`. Go 1.26.0+ is required, matching the ThinkPixel stack.

```go
import xp "thinkpixelxp/sdk/go/assignment"

scope := xp.Scope{OrganizationID: "org-demo", ProjectID: "project-demo", EnvironmentID: "test"}
client, err := xp.NewClient(scope, func(ref xp.ArtifactReference, subject xp.Subject) (bool, error) {
    // Evaluate ref using an already loaded, verified local eligibility implementation.
    // Returning true unconditionally is appropriate only for an all-eligible rule.
    return true, nil
}, xp.Options{Store: xp.NewMemoryStore()})
if err != nil { /* handle invalid client configuration */ }

// snapshotBytes comes from an authenticated adapter outside the serving path.
if !client.RefreshJSON(snapshotBytes) { /* report rejected refresh; old config remains */ }
result, err := client.Decide("support-ab", xp.Subject{Unit: "user", SubjectID: "user-001"}, "production", "workflow-001")
if err != nil { /* handle invalid input */ }
if result.Status == "assigned" {
    assignment := result.Assignment
    _ = assignment // retain/publish evidence, then apply normal runtime authorization
}
```

`RefreshFrom(func() ([]byte, error))` handles loader errors without changing the
current snapshot. `ParseSnapshot` performs strict JSON wire validation; `Refresh`
accepts typed Snapshot values. Go zero-valued fields are intentional values in
that typed API; use the JSON entry point for untrusted wire input. Client refresh
and the provided MemoryStore are safe for concurrent calls. Use one shared store
when multiple clients must retain the same subject/workflow facts.

## Python

Python 3.10+; add `sdk/python` to the application module path:

```python
from thinkpixel_xp import DecisionClient, MemoryAssignmentStore

client = DecisionClient(scope, eligibility=local_eligibility, store=MemoryAssignmentStore())
accepted = client.refresh(snapshot)  # parsed JSON object, copied and validated
result = client.decide("support-ab", {"unit": "user", "subject_id": "user-001"},
                       workflow_instance_id="workflow-001")
```

`refresh_from(loader)` catches loader failures and retains the last valid config.
The local eligibility callable receives `(artifact_reference, subject)` and must
return a boolean. Client refresh and MemoryAssignmentStore use locks.

## Node.js

Node.js 22+; import the ES module directly:

```javascript
import { DecisionClient, MemoryAssignmentStore } from './sdk/node/thinkpixel-xp.mjs';

const client = new DecisionClient(scope, localEligibility, { store: new MemoryAssignmentStore() });
const accepted = client.refresh(snapshot);
const result = client.decide('support-ab', { unit: 'user', subject_id: 'user-001' },
                             'production', 'workflow-001');
```

`refreshFrom(loader)` is synchronous, as are eligibility and store operations.
Do not pass async callbacks or promises. Perform asynchronous loading separately,
then pass the completed snapshot to `refresh`.

## Integration requirements

- Load a validated snapshot before online assignment; an empty client returns
  `no_config`. Authenticate its source and scope outside the SDK.
- Bind eligibility to the snapshot's immutable artifact and execute it locally.
  SDK callbacks receive copies; they cannot mutate accepted configuration.
- Supply stable request, user, session, or workflow subject IDs. Workflow-scoped
  subjects also require a matching workflow ID. Existing workflow pins accept
  their original subject across later iteration changes.
- Memory stores last for the lifetime of the supplied store object. They are not
  a ledger or persistent database. For restarts/multiple processes, implement the
  contract's atomic Store/resolve interface in an application-owned local durable
  adapter. Preserve assignment IDs, original timestamps, and snapshot provenance.
  Do not add synchronous control-plane/network lookups to this port.
- Eligibility and store callbacks must be synchronous and non-reentrant; do not
  call the same client's decision method from them. Go callbacks report errors
  with `error`; Python/Node callbacks may throw. Programming panics in Go are not
  converted to result statuses.
- Only `assigned` includes an assignment. Other statuses mean the application
  continues its normal serving behavior without fabricating XP evidence.
  `state_error` includes storage failure or conflicts between a supplied subject
  and an existing pin/current unit. Invalid standalone input shape/IDs raise an
  error (Go returns `error`).
- Calls observing a snapshot just before a concurrent refresh may finish using
  it. Pause is prospective and never revokes runtime authority or recalls a run.

Clock and assignment-ID providers can be injected for tests (`Options` in Go,
`clock`/`id_factory` in Python, `clock`/`idFactory` in Node). Production defaults
use UTC time and random UUIDs. Event IDs are allocated by the future publisher;
the SDK does not emit event envelopes or exposures.

## Verification and vector generation

With Go 1.26.0+, Node.js 22+, Python 3.10+, and Make on PATH, run from the
repository root:

```sh
python3 -m venv .venv
.venv/bin/python -m pip install -r requirements-dev.txt
make verify PYTHON=.venv/bin/python
```

The gate runs historical semantic tests, shared SDK golden/lifecycle tests,
control-plane/adapter unit tests, Go race tests, `go vet`, formatting checks, and
vector drift detection. Tests build a Go conformance driver in a temporary directory.
`make verify-postgres` separately runs real PostgreSQL integration tests in a
disposable container; see the [run guide](control-plane.md).

`make vectors` regenerates `contracts/assignment/v1/vectors.json` from the
standalone script. Review regenerated bytes and all SDK results together; never
edit the generated golden file directly to make a failing SDK pass.
