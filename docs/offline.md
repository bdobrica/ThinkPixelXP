# Compare two pipelines offline

Run one trial per arm of a published scenario. The CLI writes one JSON summary per
attempted arm and saves the corresponding v1 evaluation envelopes when the runtime
confirms execution.

## Prerequisites

- Go 1.26.0 and an XP control service with read access to the published dataset,
  both pipeline versions, and the deterministic evaluator.
- Read access to the scoped snapshot and evaluator artifacts. Use the same
  [directory or S3 configuration](storage.md) as the registry for that scope.
- A deployed runtime adapter implementing the [offline trial contract](contracts/offline.md)
  with independent Run authorization and a scoped producer credential for
  [XP event ingress](event-backbone.md).

Use a published evaluator with the exact implementation, configuration, and output
schema bytes in the [offline contract](contracts/offline.md#inputs-and-comparison).
Store these bytes as ordinary scoped artifacts and publish their digest references
in a deterministic `EvaluatorDefinition` through the [control plane](control-plane.md).

## Run and inspect

From the repository root, build the CLI and set the service origins and protected
bearer-token file paths. Supply your published records' scope and the actor ID of
the ingress credential.

```sh
go build -o xp-offline ./cmd/xp-offline
export XP_ORGANIZATION_ID=demo XP_PROJECT_ID=experiment XP_ENVIRONMENT_ID=development
export XP_OFFLINE_CONTROL_URL=https://control.example.com XP_OFFLINE_CONTROL_TOKEN_FILE=/secure/control.token
export XP_OFFLINE_RUNTIME_URL=https://runtime.example.com XP_OFFLINE_RUNTIME_TOKEN_FILE=/secure/runtime.token
export XP_OFFLINE_EVENTS_URL=https://events.example.com XP_OFFLINE_EVENTS_TOKEN_FILE=/secure/events.token
export XP_OFFLINE_PRODUCER_ID=offline-runner
```

Save the selections below as `run.json`, replacing the IDs and versions with your
published records. Select a scenario with expected state or expected outcomes.

```json
{
  "schema_version": "1.0.0",
  "dataset_id": "support-synthetic",
  "dataset_version": 1,
  "scenario_id": "resolve-ticket",
  "control": {"pipeline_id": "support", "pipeline_version": 1},
  "candidate": {"pipeline_id": "support", "pipeline_version": 2},
  "evaluator": {"evaluator_id": "scenario-exact", "evaluator_version": 1}
}
```

```sh
./xp-offline run run.json compare-001
cat compare-001/control.json compare-001/candidate.json
```

The result directory must be new and have an operator-owned parent. On completion,
stdout contains `control` and `candidate` JSON lines with the snapshot digest,
scenario ID, pipeline reference, execution and evaluation event IDs, status,
boolean score, and whether event ingress accepted the envelope. `score: false`
means the completed trial differed from expectations. A failed or unconfirmed
trial exits nonzero. `control.json` and `candidate.json` contain the exact event
bodies submitted to XP ingress, without raw fixture or returned state. The
corresponding `.trial.json` files record dispatch identities before the runtime
call so an interrupted command can be reconciled.

When ingress does not confirm custody, use the saved envelope to retry delivery
with the same producer credential. For an unconfirmed trial, use the saved
trial ID to reconcile with the runtime before running again. Starting a new
comparison creates new trials.

| Setting | Default and use |
| --- | --- |
| `XP_OFFLINE_REQUEST_TIMEOUT` | `30s` per publication read, artifact read, or event submission. |
| `XP_OFFLINE_TRIAL_TIMEOUT` | `2m` per runtime trial, including preparation and teardown. |
| `XP_ALLOW_LOOPBACK_HTTP` | HTTPS by default. `1` enables HTTP for literal loopback origins. |

Set positive Go durations such as `45s`. The per-scenario turn, tool-call, and cost
caps come from the published snapshot. Runtime policy can impose stricter limits.

## Verify the workflow

```sh
make verify-offline
```

The target requires Go and Docker. It builds the same `xp-offline` CLI and uses a
disposable PostgreSQL registry, ordinary scoped artifact reads and event ingress,
and an external runtime fixture. It checks comparison results and retained evidence
as well as runtime denial, over-cap reporting, and ingress failure.
