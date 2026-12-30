# Judge a synthetic offline trial

## Try and publish a judge

Start with one completed synthetic offline trial. Set `JUDGE_SOURCE` to its
saved evaluation envelope. Use the same scope, artifact store, and service
configuration as the [offline quick start](offline.md#quick-start). Store a
scoped judge input artifact with the same
`execution_id`, evidence “Refunded 15 USD to the original payment method.”
and answer “We refunded 15 USD.” Set `JUDGE_INPUT_DIGEST` to that artifact's
digest. Use the [worker settings below](#worker-configuration) and set
`JUDGE_PUBLISH_TOKEN_FILE` to a control credential with publication access.
The CLI also needs write access to the configured scoped artifact store.
Review the synthetic evidence and answer before sending them to the judge.

Run this in a private working directory. Both drafts use the same trial.

<!-- judge-tree-acceptance -->
```sh
cat > judge.json <<'JSON'
{
  "schema_version": "1.0.0",
  "model": "jev-1.16.0",
  "checks": [
    {"id": "refund-amount", "question": "Does the answer state the refund amount and currency shown in the evidence?"}
  ]
}
JSON
xp-offline judge try "$JUDGE_SOURCE" judge.json "$JUDGE_INPUT_DIGEST" > basic.json

cat > judge.json <<'JSON'
{
  "schema_version": "1.0.0",
  "model": "jev-1.16.0",
  "checks": [
    {"id": "refund-amount", "question": "Does the answer state the refund amount and currency shown in the evidence?"},
    {"id": "payment-method", "question": "Does the answer explicitly state that the refund went to the original payment method?"}
  ]
}
JSON
xp-offline judge try "$JUDGE_SOURCE" judge.json "$JUDGE_INPUT_DIGEST" > strict.json
cat basic.json strict.json

XP_OFFLINE_CONTROL_TOKEN_FILE="$JUDGE_PUBLISH_TOKEN_FILE" \
  xp-offline judge publish judge.json refund-check 1
job=$(xp-offline judge submit "$JUDGE_SOURCE" refund-check 1 "$JUDGE_INPUT_DIGEST")
xp-offline judge work "$job"
xp-offline judge result "$job" > judgment.json
xp-offline judge explain "$job"
```

In this example, the basic judge should pass. The stricter judge should
record `refund-amount → payment-method → fail`. Each step shows Jev's answer
and where XP went next. The saved judgment pins `refund-check` version 1 and
the decision path's digest. `judge explain` verifies that digest and displays
the retained path. The path shows how XP derived the verdict from Jev's
answers. Each answer is still a model judgment.

Checks pass in order and stop at the first failure by default. To branch,
set a check's `on_pass` or `on_fail` to a later check ID or to `pass` or
`fail` to end the judgment. Use `pass_when` and `fail_when` to override the
criteria for an individual check. Use descriptive IDs so the saved path is
easy to read. `XP_JUDGE_MAX_CHECKS` defaults to 8. The inference deadline is
`XP_OFFLINE_REQUEST_TIMEOUT` for the whole path. Publish any edited judge
under a new version.

## Use an existing single-question judge

Use the offline CLI to queue a model judgment for one completed trial. The worker
scores whether a synthetic support reply accurately explains the resolution in
the supplied evidence.

## Before you start

Build `xp-offline` and configure its [scope, registry, artifact resolver and
event ingress](offline.md#quick-start). Run an offline comparison and set
`JUDGE_SOURCE` to an arm's saved evaluation envelope. Use synthetic data for this
pilot. Have a human review the supporting evidence and answer before sending
them to the configured judge endpoint.

Publish `resolution-check` version 1 as a model evaluator using the
[existing evaluator publication API](contracts/control-plane.md#registry-and-operations).
Supply these six immutable artifact references.

| Field | Artifact JSON |
| --- | --- |
| `implementation` | `{"adapter":"thinkpixel-xp-jev-binary","version":"1.0.0"}` |
| `configuration` | `{}` |
| `judge_model` | `{"model":"jev-1.16.0"}` |
| `judge_prompt` | `{"question":"Does the answer accurately explain the resolution shown in the evidence?"}` |
| `rubric` | `{"pass":"The answer explains the resolution and its material details accurately.","fail":"The answer omits or misstates a material detail of the resolution."}` |
| `output_schema` | `{"type":"boolean"}` |

Store a JSON artifact with `execution_id` from the saved evaluation target and
two text fields, `evidence` and `answer`. Set `JUDGE_INPUT_DIGEST` to its
`sha256:…` digest. The worker uses those two fields as the only trial data
sent to Jev.

### Run a published single-question judge

Submit returns a job ID as soon as the job is saved. The worker can run later
in a separate process with the same scope and queue path. This example starts
the worker immediately so you can retrieve the saved result in the same shell.

<!-- judge-acceptance -->
```sh
job=$(xp-offline judge submit "$JUDGE_SOURCE" resolution-check 1 "$JUDGE_INPUT_DIGEST")
xp-offline judge work "$job"
xp-offline judge result "$job" > judgment.json
cat judgment.json
```

Look for `payload.score` and `payload.evaluator`. A completed judgment pins the
published evaluator version and keeps the original offline execution target.
Its own trace identifies the judge call. The original evaluation still holds
any runtime trace from the trial.

## Worker configuration

Set `XP_JUDGE_QUEUE` to the database path in a private local directory. Give
the worker `XP_JUDGE_JEV_URL` (for example, `https://api.typesafe.ai`) and
`XP_JUDGE_JEV_TOKEN_FILE` with the dedicated key issued for that endpoint.
An origin uses `/v1/systemone`. For an authorized System One-compatible
gateway, supply its full request URL. `XP_OFFLINE_REQUEST_TIMEOUT` defaults to
30 seconds. Configure `XP_JUDGE_OTLP_TRACES_URL` with your trusted OTLP/HTTP
trace endpoint (full URL, including the trace path) to export purpose-tagged
traces. The worker inherits scope and ingress producer settings from
`xp-offline`.

## Calibrate the judge

Keep human labels separately from the evidence you submit. Include correct
replies and plausible near misses. For example, if the evidence confirms a
refund of 15 USD to the original payment method, label “We refunded 15 USD to
your original payment method” as true and “We issued a 15 USD store credit”
as false. Use a distinct offline trial for each answer and run the same quick
start for each. Save the envelopes and make a `labels.json` array with one
`judgment` file path and boolean `expected` value per trial.

<!-- judge-calibration -->
```sh
python3 - <<'PY'
import json
from pathlib import Path

labels = json.loads(Path("labels.json").read_text())
counts = dict(true_pass=0, true_fail=0, false_pass=0, false_fail=0)
executions = set()
evaluator = {"evaluator_id": "resolution-check", "evaluator_version": 1}
for row in labels:
    expected = row["expected"]
    event = json.loads(Path(row["judgment"]).read_text())
    payload = event["payload"]
    score = payload.get("score")
    target = payload["target"]
    execution = target["execution_id"]
    if (type(expected) is not bool or type(score) is not bool
            or event["execution_purpose"] != "evaluation"
            or target["execution_purpose"] != "offline"
            or payload["status"] != "completed" or payload["evaluator"] != evaluator
            or execution in executions):
        raise SystemExit("Expected distinct completed offline judgments from resolution-check v1")
    executions.add(execution)
    key = ("true_" if score == expected else "false_") + ("pass" if score else "fail")
    counts[key] += 1
negatives = counts["true_fail"] + counts["false_pass"]
positives = counts["true_pass"] + counts["false_fail"]
if not negatives or not positives:
    raise SystemExit("Provide both human pass and human fail labels")
counts["false_pass_rate"] = counts["false_pass"] / negatives
counts["agreement"] = (counts["true_pass"] + counts["true_fail"]) / len(labels)
print(json.dumps(counts, sort_keys=True))
PY
```

Review false passes before selecting an evaluator for broader use. Exact state,
budget and tool-count checks continue to use their published deterministic
evaluators.

See the [judge contract](contracts/judge.md) for job recovery and artifact
formats.
