# Compare two pipelines offline

Run one trial per arm of a published scenario. The CLI writes one JSON summary per
attempted arm and saves the corresponding v1 evaluation envelopes when the runtime
confirms execution.

## Quick start

Put `xp-offline` on your PATH. To build it from the repository root with Go
1.26.0, run `go build -o xp-offline ./cmd/xp-offline`.

Have a published dataset snapshot, two published pipeline versions, and a
published [deterministic evaluator](contracts/offline.md#inputs-and-comparison)
in the same scope. The scenario needs expected state or expected outcomes.
Use a [runtime adapter](contracts/offline.md#runtime-adapter) that can authorize
and execute both versions. For ThinkPixel deployments, see the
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
  "schema_version": "1.0.0",
  "dataset_id": "support-synthetic",
  "dataset_version": 1,
  "scenario_id": "resolve-ticket",
  "control": {"pipeline_id": "support", "pipeline_version": 1},
  "candidate": {"pipeline_id": "support", "pipeline_version": 2},
  "evaluator": {"evaluator_id": "state-check", "evaluator_version": 1}
}
JSON

xp-offline run run.json compare-001
for arm in control candidate; do
  cat "compare-001/$arm.json"
  printf '\n'
done
```

Expect one summary for each arm with `status` set to `completed` and
`accepted_by_ingress` set to `true`, followed by the two saved evaluation
envelopes. A `score` of `true` means the trial matched expectations, and
`false` means it differed. In each envelope, `payload.target` identifies the
snapshot digest, scenario, pipeline version, and runtime execution.

## Recover an interrupted run

A failed or unconfirmed trial exits nonzero. The `.trial.json` files retain
dispatch identities, and `control.json` and `candidate.json` retain the exact
event bodies when execution is confirmed.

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
score `true` and the candidate score `false`. The test checks both summaries and
the inspected envelopes against durable ingress records. It also checks runtime
denial, over-cap reporting, and ingress failure.
