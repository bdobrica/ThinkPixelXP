# Compare two pipelines offline

Compare two versions using a published scenario's trial count. The CLI writes one
JSON summary per attempted trial and saves each confirmed evaluation envelope.

## Quick start

Put `xp-offline` on your PATH. To build it from the repository root with Go
1.26.0, run `go build -o xp-offline ./cmd/xp-offline`.

Have a published dataset snapshot, two published pipeline versions, and a
published [deterministic evaluator](contracts/offline.md#inputs-and-comparison)
in the same scope. The scenario needs expected state or expected outcomes.
Use a [runtime adapter](contracts/offline.md#runtime-adapter) that supports
`1.1.0` trial requests and can authorize and execute both pipeline versions.
For ThinkPixel deployments, see the
[governed AR adapter guide](offline-thinkpixel.md).

Export these settings for your environment. Use protected files for the three
bearer credentials.

| Settings | Supply |
| --- | --- |
| `XP_ORGANIZATION_ID`, `XP_PROJECT_ID`, `XP_ENVIRONMENT_ID` | Scope of the published records. |
| `XP_OFFLINE_CONTROL_URL`, `XP_OFFLINE_CONTROL_TOKEN_FILE` | Control service origin and scoped read credential file. |
| `XP_OFFLINE_RUNTIME_URL`, `XP_OFFLINE_RUNTIME_TOKEN_FILE` | Runtime adapter origin and its caller credential file. |
| `XP_OFFLINE_EVENTS_URL`, `XP_OFFLINE_EVENTS_TOKEN_FILE`, `XP_OFFLINE_PRODUCER_ID` | [Event ingress](event-backbone.md) origin, scoped producer credential file, and its actor ID. |
| Artifact storage | Set `XP_ARTIFACT_ROOT` to the same directory root used by the registry. For S3, set `XP_ARTIFACT_BACKEND=s3` and use the [S3 settings](storage.md#configuration-and-production-boundary). |

In a new directory you own, run the following with your published IDs and
versions. The CLI creates `compare-001`, which must be a new path.

<!-- offline-acceptance -->
```sh
cat > run.json <<'JSON'
{
  "schema_version": "1.1.0",
  "dataset_id": "support-synthetic",
  "dataset_version": 1,
  "scenario_id": "resolve-ticket",
  "control": {"pipeline_id": "support", "pipeline_version": 1},
  "candidate": {"pipeline_id": "support", "pipeline_version": 2},
  "evaluator": {"evaluator_id": "state-check", "evaluator_version": 1}
}
JSON

xp-offline run run.json compare-001
for event in compare-001/*.json; do
  case "$event" in *.trial.json) continue ;; esac
  cat "$event"
  printf '\n'
done
```

Expect two summaries per published `trial_count`, one for each arm at each
zero-based `trial_index`. The CLI runs the control and candidate in that order
for each index, with a fresh deadline, initial state and caps on every trial.
Completed summaries show `accepted_by_ingress: true` once ingress confirms custody.
A `score` of `true` means the trial matched expectations, and `false` means it
differed. Each saved envelope identifies the snapshot digest, scenario, pipeline
version, trial index, and runtime execution in `payload.target`.

The published count applies to **each** version. A count of 3 can consume up to
six times the scenario's per-trial cost cap. Use a `1.0.0` run file for one trial
per arm, including with adapters that only support the original contract.

## Compare a tool-enabled scenario

Publish a synthetic scenario with a fresh Workspace fixture, one trial per
variant, `max_turns: 1`, `max_tool_calls: 1`, and an explicit cost cap.
Authorize the tool in the runtime and have its adapter return the observed
Workspace state. The published cap limits that authority for each trial.

The example uses a synthetic ticket that starts open. Set
`expected_state.workspace_artifact_digest` to the SHA-256 digest of the exact
file bytes `{"ticket_status":"resolved"}`, using the `sha256:` prefix. Leave
expected outcomes empty. Use two published treatments that set the ticket to
different states through the authorized tool. With the environment from the
quick start, run:

<!-- offline-tool-acceptance -->
```sh
cat > tool-run.json <<'JSON'
{
  "schema_version": "1.1.0",
  "dataset_id": "support-synthetic",
  "dataset_version": 1,
  "scenario_id": "resolve-ticket-with-tool",
  "control": {"pipeline_id": "support", "pipeline_version": 1},
  "candidate": {"pipeline_id": "support", "pipeline_version": 2},
  "evaluator": {"evaluator_id": "state-check", "evaluator_version": 1}
}
JSON

xp-offline run tool-run.json tool-compare-001
cat tool-compare-001/control.json
printf '\n'
cat tool-compare-001/candidate.json
printf '\n'
```

In the acceptance fixture the control resolves the ticket and the candidate
sets it to pending. Expect a control score of `true` and a candidate score of
`false`. Each trial gets a fresh Workspace and its own call budget.

## Recover an interrupted run

After a confirmed runtime failure, the comparison runs the remaining trials and
exits nonzero. An unconfirmed trial, inconsistent receipt, or unconfirmed ingress
custody stops dispatch.
The `.trial.json` files retain dispatch identities, and their matching `.json`
files retain the exact event bodies when execution is confirmed. Index zero uses
`control.json` and `candidate.json`. Later indices append a three-digit suffix
such as `control-001.json`.

When ingress does not confirm custody, use the saved envelope to retry delivery
with the same producer credential. For an unconfirmed trial, use the saved
trial ID to reconcile with the runtime before running again. Starting a new
comparison creates new trials.

## Optional settings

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

The target requires Go and Docker. It runs the quick start above verbatim with the
production CLI, a disposable PostgreSQL registry, scoped artifact storage, XP
event ingress, and an external runtime fixture. The fixture makes the control
score `true` and the candidate score `false`. The test checks all summaries and
saved envelopes against durable ingress records. It also checks compatibility
with one-trial runs, runtime denial, over-cap reporting, and ingress failure.
It also runs the tool-enabled example through the production ThinkPixel adapter.
The disposable AG and AR fixtures authorize one ticket write per trial and
reject a second write before it reaches the Workspace. See the
[ThinkPixel configuration](offline-thinkpixel.md#one-governed-tool-call) for the
reference adapter's requirements.
