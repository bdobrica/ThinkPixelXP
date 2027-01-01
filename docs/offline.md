# Compare two pipelines offline

Compare two versions using a published scenario's trial count. The CLI writes one
JSON summary per attempted trial and saves each confirmed evaluation envelope.

## Quick start

Put `xp-offline` on your PATH. To build it from the repository root with Go
1.26.0, run `go build -o xp-offline ./cmd/xp-offline`.

Have a published dataset snapshot, two published pipeline versions, and a
published [deterministic evaluator](contracts/offline.md#inputs-and-comparison)
in the same scope. The exact JSON evaluator needs expected state or expected outcomes.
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

## Check one final-state field

Using the environment from the quick start, publish `state-check` version 2 as
a deterministic evaluator with the [final-state field artifacts](contracts/offline.md#final-state-field-evaluator).
Use the [evaluator definition example](../contracts/v1/examples/evaluator.json)
with your scope and artifact digests, then POST it to the scoped `/evaluators`
endpoint. Set its configuration artifact to `{"field":"ticket_status"}`.
Publish a scenario `check-ticket-status` with one trial per arm, `expected_state`
set to `{"ticket_status":"resolved"}`, and `expected_outcomes` set to `{}`.

<!-- offline-field-acceptance -->
```sh
cat > field-run.json <<'JSON'
{
  "schema_version": "1.1.0",
  "dataset_id": "support-synthetic",
  "dataset_version": 1,
  "scenario_id": "check-ticket-status",
  "control": {"pipeline_id": "support", "pipeline_version": 1},
  "candidate": {"pipeline_id": "support", "pipeline_version": 2},
  "evaluator": {"evaluator_id": "state-check", "evaluator_version": 2}
}
JSON

xp-offline run field-run.json field-compare-001
for arm in control candidate; do
  cat "field-compare-001/$arm.json"
  printf '\n'
done
```

In this example, both arms return an extra `attempts` field. The control
returns `ticket_status: "resolved"` and scores `true`. The candidate returns
`ticket_status: "pending"` and scores `false`. Both trials complete and both saved
envelopes identify `state-check` version 2 in `payload.evaluator`.

## Validate final state against a JSON Schema

Using the environment from the quick start, publish `state-check` version 3 as
a deterministic evaluator. Use the [evaluator definition example](../contracts/v1/examples/evaluator.json)
with your scope and the [schema evaluator artifacts](contracts/offline.md#final-state-schema-evaluator),
then POST it to the scoped `/evaluators` endpoint. Store the following JSON
Schema as its configuration artifact.

<!-- offline-final-state-schema -->
```json
{
  "type": "object",
  "required": ["ticket_status"],
  "properties": {"ticket_status": {"type": "string"}}
}
```

Publish a scenario `validate-ticket-state` with one trial per arm and both
`expected_state` and `expected_outcomes` set to `{}`. Run the comparison in a
directory you own.

<!-- offline-schema-acceptance -->
```sh
cat > schema-run.json <<'JSON'
{
  "schema_version": "1.1.0",
  "dataset_id": "support-synthetic",
  "dataset_version": 1,
  "scenario_id": "validate-ticket-state",
  "control": {"pipeline_id": "support", "pipeline_version": 1},
  "candidate": {"pipeline_id": "support", "pipeline_version": 2},
  "evaluator": {"evaluator_id": "state-check", "evaluator_version": 3}
}
JSON

xp-offline run schema-run.json schema-compare-001
for arm in control candidate; do
  cat "schema-compare-001/$arm.json"
  printf '\n'
done
```

The control returns `{"ticket_status":"resolved"}` and scores `true`. The
candidate returns `{"ticket_status":7}` and scores `false`. Both evaluations
complete and identify `state-check` version 3 in `payload.evaluator`.

## Assert exactly one tool call

Using the environment from the quick start, publish `state-check` version 4
as a deterministic evaluator. Use the [evaluator definition example](../contracts/v1/examples/evaluator.json)
with your scope and the [tool-call count artifacts](contracts/offline.md#tool-call-count-evaluator),
then POST it to the scoped `/evaluators` endpoint. Store this JSON as its
configuration artifact.

<!-- offline-tool-call-count-config -->
```json
{"tool_calls":1}
```

Publish `check-ticket-tool-count` with one trial per arm, `max_turns: 1`,
`max_tool_calls: 1`, a cost cap, and empty `expected_state` and
`expected_outcomes`. Configure the control to use the authorized ticket tool
once and the candidate to complete without calling it. Run the comparison in
a directory you own.

<!-- offline-tool-call-count-acceptance -->
```sh
cat > tool-count-run.json <<'JSON'
{
  "schema_version": "1.1.0",
  "dataset_id": "support-synthetic",
  "dataset_version": 1,
  "scenario_id": "check-ticket-tool-count",
  "control": {"pipeline_id": "support", "pipeline_version": 1},
  "candidate": {"pipeline_id": "support", "pipeline_version": 2},
  "evaluator": {"evaluator_id": "state-check", "evaluator_version": 4}
}
JSON

xp-offline run tool-count-run.json tool-count-compare-001
for arm in control candidate; do
  cat "tool-count-compare-001/$arm.json"
  printf '\n'
done
```

Both trials complete within the scenario's cap. The control scores `true`
for one call and the candidate scores `false` for zero calls. Both saved
evaluations identify `state-check` version 4 in `payload.evaluator`.

## Assert a maximum trial cost

Using the environment from the quick start, publish `state-check` version 5
as a deterministic evaluator. Use the [evaluator definition example](../contracts/v1/examples/evaluator.json)
with your scope and the [cost evaluator artifacts](contracts/offline.md#trial-cost-evaluator),
then POST it to the scoped `/evaluators` endpoint. Store this JSON as its
configuration artifact.

<!-- offline-trial-cost-config -->
```json
{"max_cost":{"currency":"USD","micros":20}}
```

Publish `check-ticket-cost` with one trial per arm, `max_turns: 1`,
`max_tool_calls: 0`, `max_cost` set to `{"currency":"USD","micros":40}`,
and empty `expected_state` and `expected_outcomes`. Use a runtime adapter
that reports measured cost in USD. Run the comparison in a directory you own.

<!-- offline-trial-cost-acceptance -->
```sh
cat > cost-run.json <<'JSON'
{
  "schema_version": "1.1.0",
  "dataset_id": "support-synthetic",
  "dataset_version": 1,
  "scenario_id": "check-ticket-cost",
  "control": {"pipeline_id": "support", "pipeline_version": 1},
  "candidate": {"pipeline_id": "support", "pipeline_version": 2},
  "evaluator": {"evaluator_id": "state-check", "evaluator_version": 5}
}
JSON

xp-offline run cost-run.json cost-compare-001
for arm in control candidate; do
  cat "cost-compare-001/$arm.json"
  printf '\n'
done
```

In the acceptance example, the control reports 10 USD micros and scores
`true`. The candidate reports 25 USD micros and scores `false`. Both trials
complete within the 40 USD micros cap, and both saved evaluations identify
`state-check` version 5 in `payload.evaluator`.

## Open a saved comparison

From the same directory as the [cost assertion run](#assert-a-maximum-trial-cost),
generate a report after the runner exits. Keep the saved trial intents and
evaluation envelopes together in the results directory.

<!-- offline-comparison-browser -->
```sh
umask 077
xp-offline compare cost-compare-001 > cost-compare-001/comparison.html
```

Open `cost-compare-001/comparison.html` in your browser. For trial index 0,
the control shows `support v1`, **Completed**, `state-check v5`, and **true**.
The candidate shows `support v2`, **Completed**, `state-check v5`, and **false**.
Both arms show **Trace unavailable** when the runtime recorded no trace.
For traced runs, [configure links to the recorded spans](#open-both-traces-from-the-comparison-report).

The report works from local files and uses your file permissions. It pairs
repeated trials by index and labels a trial intent without a saved evaluation
**Unconfirmed**. A missing arm is **Not recorded**. Saved
evaluations show their status and score even if ingress custody was uncertain.
The HTML contains scoped trial metadata, so keep it with the private results.

Run the browser acceptance check with `make verify-offline-browser` using
Docker, Go, Chromium, and Node.js.

## Assert a maximum trial duration

Use the quick start environment with a runtime adapter that supports
[`1.3.0` timed trials](contracts/offline.md#timed-trial-receipts). Publish
`state-check` version 6 using the [evaluator definition example](../contracts/v1/examples/evaluator.json)
and the [latency evaluator artifacts](contracts/offline.md#trial-latency-evaluator).
Store this JSON as its configuration artifact.

<!-- offline-trial-latency-config -->
```json
{"max_duration_ms":500}
```

Publish `check-ticket-latency` with one trial per arm, `max_turns: 1`,
`max_tool_calls: 0`, a cost cap, and empty `expected_state` and
`expected_outcomes`. Run the comparison in a new directory you own.

<!-- offline-trial-latency-acceptance -->
```sh
cat > latency-run.json <<'JSON'
{
  "schema_version": "1.3.0",
  "dataset_id": "support-synthetic",
  "dataset_version": 1,
  "scenario_id": "check-ticket-latency",
  "control": {"pipeline_id": "support", "pipeline_version": 1},
  "candidate": {"pipeline_id": "support", "pipeline_version": 2},
  "evaluator": {"evaluator_id": "state-check", "evaluator_version": 6}
}
JSON

xp-offline run latency-run.json latency-compare-001
for arm in control candidate; do
  cat "latency-compare-001/$arm.json"
  printf '\n'
done
```

In the acceptance example, the runtime reports 400 ms for the control and
650 ms for the candidate. Both complete. The control scores `true` and the
candidate scores `false`. Both saved evaluations identify `state-check`
version 6 in `payload.evaluator`.

## Retrieve retained trajectory summaries

Use the [trial duration example](#assert-a-maximum-trial-duration) to publish
the scenario and evaluator. Configure `XP_ARTIFACT_BACKEND=s3` and the
[S3 settings](storage.md#configuration-and-production-boundary). Give the
runner scoped permission to read and conditionally create objects in the
`artifacts` prefix. Use a new results directory.

<!-- offline-trajectory-acceptance -->
```sh
cat > trajectory-run.json <<'JSON'
{
  "schema_version": "1.3.0",
  "dataset_id": "support-synthetic",
  "dataset_version": 1,
  "scenario_id": "check-ticket-latency",
  "control": {"pipeline_id": "support", "pipeline_version": 1},
  "candidate": {"pipeline_id": "support", "pipeline_version": 2},
  "evaluator": {"evaluator_id": "state-check", "evaluator_version": 6}
}
JSON

XP_OFFLINE_RETAIN_TRAJECTORY=1 xp-offline run trajectory-run.json trajectory-compare-001
for arm in control candidate; do
  xp-offline trajectory "trajectory-compare-001/$arm.json"
  printf '\n'
done
```

After the run exits, `xp-offline trajectory` reads the saved evaluation,
downloads its summary from the same scope, and verifies the digest before
printing the JSON bytes. Retrieval needs only the configured scope and S3
read credentials. Each summary identifies its evaluation and arm and reports
the trial's status, turn count, tool-call count, cost, and duration when the
runtime supplied one. The example reports 400 ms for control and 650 ms for
candidate. See the [retention contract](contracts/offline.md#retained-trajectory-summaries)
for the digest reference and storage requirements.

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

## Find the runtime trace for an evaluation

Use the evaluation ID from the trial summary or the saved envelope's
`payload.evaluation_id`. With the results directory from the tool comparison
above, set `EVALUATION_ID` to that value and run the lookup.

<!-- offline-trace-acceptance -->
```sh
xp-offline trace "$EVALUATION_ID" tool-compare-001
```

Look up the returned `trace_id` in your runtime's trace backend. The response
includes the runtime execution ID and, when available, the `span_id` for opening
the exact span. Each trial has its own runtime trace. The runtime adapter must
report trace context and the runtime must be configured to export and retain the
span for backend lookup.

In Jaeger, open `/trace/<trace_id>?uiFind=<span_id>` on your trace backend.
For ThinkPixelAR, compare the span's `thinkpixelar.execution.id` tag with
`execution_id` from the lookup.

### Open both traces from the comparison report

After the [tool comparison](#compare-a-tool-enabled-scenario) exits, set
`TRACE_UI_URL` to your browser-accessible Jaeger base URL. Include its path
prefix if it has one. Save the report alongside the evaluation envelopes.

<!-- offline-comparison-trace-browser -->
```sh
umask 077
XP_OFFLINE_TRACE_UI_URL="$TRACE_UI_URL" xp-offline compare tool-compare-001 > tool-compare-001/comparison.html
```

Open `tool-compare-001/comparison.html`. In the **Runtime trace** row, follow
**Open control trace** and **Open candidate trace**. Each opens a separate
Jaeger tab with the trace ID from that arm's evaluation and selects the
recorded span when a span ID is present. Use your normal browser access to Jaeger.
Without a configured backend, the report displays the saved IDs for manual lookup.
An arm with no recorded trace shows **Trace unavailable**.

## Replay recorded tool responses

Use an adapter that supports `1.2.0` replay and isolates tool calls from live
providers. Store a curated, secret-free
[tool recording](contracts/offline.md#recorded-tool-replay) as an immutable
artifact in the scenario's scope. Set `RECORDING_DIGEST` to the stored
artifact digest, including its `sha256:` prefix. Select a scenario whose
expectations can be evaluated from recorded responses and isolated state.

<!-- offline-replay-acceptance -->
```sh
cat > replay.json <<JSON
{
  "schema_version": "1.2.0",
  "dataset_id": "support-synthetic",
  "dataset_version": 1,
  "scenario_id": "check-ticket-by-replay",
  "control": {"pipeline_id": "support", "pipeline_version": 1},
  "candidate": {"pipeline_id": "support", "pipeline_version": 2},
  "evaluator": {"evaluator_id": "state-check", "evaluator_version": 1},
  "recording": {
    "digest": "$RECORDING_DIGEST",
    "media_type": "application/vnd.thinkpixel.xp.tool-recording+json"
  }
}
JSON

xp-offline run replay.json replay-001
```

In the acceptance example the control consumes the recorded lookups and scores
`true`. The candidate sends different arguments on its second call. Its
summary and saved evaluation show `status: "replay_diverged"` and
`failure_code: "REPLAY_DIVERGED"` with no score. The CLI exits nonzero after
retaining both results. Each envelope identifies its replay execution and
recording, and carries runtime trace context when supplied. For a governed
one-call comparison, use the
[ThinkPixel replay configuration](offline-thinkpixel.md#replay-one-governed-tool-response).

## Recover an interrupted run

After a confirmed runtime failure, the comparison runs the remaining trials and
exits nonzero. An unconfirmed trial, inconsistent receipt, failed trajectory upload,
or unconfirmed ingress custody stops dispatch.
The `.trial.json` files retain dispatch identities. Matching `.json` files
retain the exact event bodies for evaluations the runner saved. Index zero uses
`control.json` and `candidate.json`. Later indices append a three-digit suffix
such as `control-001.json`.

When ingress does not confirm custody, use the saved envelope to retry delivery
with the same producer credential. A failed trajectory upload leaves the trial
intent. Use its trial ID to reconcile with the runtime before running again,
as for an unconfirmed trial. Starting a new comparison creates new trials.

## Optional settings

| Setting | Default and use |
| --- | --- |
| `XP_OFFLINE_REQUEST_TIMEOUT` | `30s` per publication read, artifact read or write, or event submission. |
| `XP_OFFLINE_TRIAL_TIMEOUT` | `2m` per runtime trial, including preparation and teardown. |
| `XP_OFFLINE_RETAIN_TRAJECTORY` | `0` by default. `1` enables trajectory retention for runs with `XP_ARTIFACT_BACKEND=s3`. |
| `XP_OFFLINE_TRACE_UI_URL` | Optional operator-accessible Jaeger base URL for `xp-offline compare`, including any path prefix. Use HTTPS or explicitly enabled literal loopback HTTP. |
| `XP_ALLOW_LOOPBACK_HTTP` | HTTPS by default. `1` enables HTTP for literal loopback origins. |

Set positive Go durations such as `45s`. The per-scenario turn, tool-call, and cost
caps come from the published snapshot. Runtime policy can impose stricter limits.

## Verify the workflow

```sh
make verify-offline
```

The target requires Go and Docker. It runs the quick starts verbatim with the
production CLI, a disposable PostgreSQL registry, scoped artifact storage,
XP event ingress, and external runtime fixtures. The initial fixture makes the
control score `true` and the candidate score `false`. The test checks all summaries and
saved envelopes against durable ingress records. It also checks compatibility
with one-trial runs, runtime denial, over-cap reporting, and ingress failure.
The field-check example also verifies the saved evaluator version for both arms
and runs the same scenario with version 1 to verify exact comparison.
The schema example publishes the documented schema, checks a valid state and
a wrong-type state, and verifies the evaluator version on both saved results.
The tool-call count example checks one call versus zero through the ThinkPixel
adapter and verifies the published evaluator version on both saved results.
The trajectory example stores each arm's redacted summary in disposable RustFS
and verifies both exact-byte lookups after the runner exits. It also checks that
write refusal stops further dispatch and leaves only the trial intent.
The target runs the tool-enabled example through the production ThinkPixel adapter.
The disposable AG and AR fixtures authorize one ticket write per trial and
reject a second write before it reaches the Workspace. Each evaluation resolves
to its own exported runtime span. The replay example uses the same production
CLI and a replay-capable runtime fixture. It checks matching responses, explicit
candidate divergence, and refusal of mismatched recordings and receipts. See the
[ThinkPixel configuration](offline-thinkpixel.md#one-governed-tool-call) for the
reference adapter's requirements.
