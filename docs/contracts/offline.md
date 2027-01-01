# Offline comparison

The [1.0.0 schema](../../contracts/offline/v1/offline.schema.json) defines
`Run`, `Trial`, and `Terminal`. The
[1.1.0 schema](../../contracts/offline/v1/offline-1.1.schema.json) adds
repeated-trial `Run` and `Trial` versions. Both use the same `1.0.0` terminal
receipt. The [1.2.0 schema](../../contracts/offline/v1/offline-1.2.schema.json)
adds replay-specific `Run`, `Trial`, `Terminal`, and `Recording` documents.
The [1.3.0 schema](../../contracts/offline/v1/offline-1.3.schema.json) adds
`Run`, `Trial`, and `Terminal` documents for offline trials with measured duration.
All versions use the existing evaluation envelope and published dataset and
registry inputs. MUST and MUST NOT are normative.

## Inputs and comparison

Use one explicitly selected scoped dataset version, one scenario ID, two distinct
published pipeline versions in control/candidate order, and one published
deterministic evaluator version. XP reads these records through the authenticated
control API. The dataset snapshot and its initial-state bytes are verified by
exact digest.

| Run version | Dispatch |
| --- | --- |
| `1.0.0` | One `1.0.0` trial at index zero per arm. |
| `1.1.0` | One `1.1.0` trial per arm at every index from zero through the scenario's published `trial_count - 1`. |
| `1.2.0` | One replay trial per arm at each published index using the same recording and a fresh cursor. |
| `1.3.0` | One timed offline trial per arm at each published index. |

The runner dispatches sequentially, control then candidate at each index.
Every trial gets its own correlation ID, deadline, and full published per-trial
caps. Input and initial-state data are identical across all trials. Both arms
reuse their selected immutable pipeline references. The `1.1.0` trial version
allows indices from 0 to 999, including at the first dispatch, so an adapter
that only validates `1.0.0` can reject the request before execution.

The initial evaluator recognizes these exact published artifact bytes, with no
trailing newline:

| Evaluator field | Exact bytes |
| --- | --- |
| `implementation` | `{"algorithm":"thinkpixel-xp-exact-scenario-json","version":"1.0.0"}` |
| `configuration` | `{}` |
| `output_schema` | `{"type":"boolean"}` |

Each nonempty expected object is compared against the corresponding complete
returned object. Object member order is ignored, arrays retain order, and JSON
numbers are compared by exact value. Empty expected objects contribute no check.
At least one expected object must be nonempty. A mismatch is a completed evaluation
with score `false`. Trial failure produces a failed evaluation without a score.
Expected data stays in XP and is omitted from the trial request.

### Final-state field evaluator

Publish a deterministic evaluator version with these artifacts:

| Evaluator field | Content |
| --- | --- |
| `implementation` | Exact bytes `{"algorithm":"thinkpixel-xp-final-state-field","version":"1.0.0"}` with no trailing newline. |
| `configuration` | A JSON object with one required nonempty string, `field`, and no other properties. See the [configuration schema](../../contracts/offline/v1/final-state-field-1.0.schema.json). |
| `output_schema` | Exact bytes `{"type":"boolean"}` with no trailing newline. |

XP verifies the scoped published artifacts by digest before dispatching any trial.
`field` names one literal, case-sensitive top-level member in the scenario's
`expected_state` and the terminal `final_state`. The expected member MUST be
present before dispatch. A completed trial scores `true` when the returned
member is present and equal to the expected JSON value under the same exact
comparison rules as above. A missing or different returned member scores `false`.
An explicit `null` matches an explicit `null`. Other top-level fields and
`expected_outcomes` do not affect the score. The evaluation envelope pins the
selected published evaluator ID and version for each arm. The field evaluator
uses the existing runtime adapter and evidence wire contracts.

### Final-state schema evaluator

Publish a deterministic evaluator version with these artifacts:

| Evaluator field | Content |
| --- | --- |
| `implementation` | Exact bytes `{"algorithm":"thinkpixel-xp-final-state-schema","version":"1.0.0"}` with no trailing newline. |
| `configuration` | A self-contained JSON Schema document for the terminal `final_state`. |
| `output_schema` | Exact bytes `{"type":"boolean"}` with no trailing newline. |

XP verifies the scoped published artifacts by digest and compiles the schema
once before dispatch. Invalid schemas and unresolved references abort the run
before either trial starts. JSON Schema defaults to Draft 2020-12 when
`$schema` is omitted. References can resolve within the configuration or to
bundled metaschemas. The evaluator performs no network or filesystem lookups
to resolve schemas. Regex keywords support Go's regular expression syntax.
Draft 2020-12 `format` is an annotation.

Each completed trial scores `true` if its terminal `final_state` satisfies the
schema and `false` if validation fails. The entire returned state is the instance,
with no coercion or application of defaults. Scenario expectations and terminal
`outcomes` do not affect the score. Failed and diverged trials retain their
existing scoreless statuses. Each evaluation identifies the immutable published
evaluator version. Changing the schema requires publishing a new evaluator
version. The runtime adapter and evidence use the existing wire contracts.

### Tool-call count evaluator

Publish a deterministic evaluator version with these artifacts.

| Evaluator field | Content |
| --- | --- |
| `implementation` | Exact bytes `{"algorithm":"thinkpixel-xp-tool-call-count","version":"1.0.0"}` with no trailing newline. |
| `configuration` | A JSON object with one required integer, `tool_calls`, from 0 through 9007199254740991. See the [configuration schema](../../contracts/offline/v1/tool-call-count-1.0.schema.json). |
| `output_schema` | Exact bytes `{"type":"boolean"}` with no trailing newline. |

XP verifies the scoped published artifacts by digest and validates the
configuration before dispatch. After receipt and cap validation, a completed
trial scores `true` when the terminal receipt's `tool_calls` equals the
configured count, and `false` when it differs. The scenario's `max_tool_calls`
continues to constrain execution. The assertion uses measured usage and ignores
scenario expectations, `final_state`, and `outcomes`. Failed and diverged
trials retain their scoreless statuses. Each saved evaluation pins the selected
published evaluator version.

### Trial cost evaluator

Publish a deterministic evaluator version with these artifacts.

| Evaluator field | Content |
| --- | --- |
| `implementation` | Exact bytes `{"algorithm":"thinkpixel-xp-trial-cost","version":"1.0.0"}` with no trailing newline. |
| `configuration` | A JSON object with one required `max_cost` containing `currency` and `micros` in the same format as the scenario cost cap. See the [configuration schema](../../contracts/offline/v1/trial-cost-1.0.schema.json). |
| `output_schema` | Exact bytes `{"type":"boolean"}` with no trailing newline. |

XP verifies the scoped published artifacts by digest and validates the
configuration before dispatch. The evaluator's currency must match the
scenario's cost currency. XP rejects a mismatch before dispatch.

After receipt and cap validation, a completed trial scores `true` when the
terminal receipt's measured cost is at most the configured amount, and
`false` when it exceeds that amount. The comparison uses integer micros in
the reported currency. The scenario's `max_cost` is the cap sent to the
runtime for enforcement. Scenario expectations, `final_state`, and `outcomes`
have no effect on the score. Failed and diverged trials retain their
scoreless statuses. Each saved evaluation pins the selected published
evaluator version using the existing evidence contract.

### Trial latency evaluator

Publish a deterministic evaluator version with these artifacts.

| Evaluator field | Content |
| --- | --- |
| `implementation` | Exact bytes `{"algorithm":"thinkpixel-xp-trial-latency","version":"1.0.0"}` with no trailing newline. |
| `configuration` | A JSON object with one required integer, `max_duration_ms`, from 0 through 9007199254740991. See the [configuration schema](../../contracts/offline/v1/trial-latency-1.0.schema.json). |
| `output_schema` | Exact bytes `{"type":"boolean"}` with no trailing newline. |

XP verifies the scoped published artifacts by digest, validates their
configuration, and requires a `1.3.0` run before dispatch. After receipt and cap
validation, a completed trial scores `true` when its `duration_ms` is at most
`max_duration_ms` and `false` when it exceeds that threshold. Scenario
expectations, final state and outcomes have no effect on the score. The
threshold applies to scoring. The trial deadline and scenario caps still
govern execution, and failed trials remain scoreless. Both arms pin the
published evaluator version in their evaluation envelopes.

## Runtime adapter

The configured adapter serves `POST /v1/offline-trials` with JSON and independently
scoped caller authentication. XP supplies an opaque correlation `trial_id`, exact
pipeline and snapshot references, the scenario ID and zero-based trial index,
the scenario input, the retained initial-state reference and bytes, and per-trial
caps and deadline. Artifact locators carry no retrieval authority. Expected
results and control or evidence credentials never cross this boundary.

The adapter MUST:

- Independently authorize the caller, scope, and underlying Run before executing.
  The trial ID, execution purpose, artifact references, and XP caps grant no authority.
- Resolve the exact scoped pipeline version and its pinned components. Fail if
  they cannot be executed. A silent substitution would change the treatment.
- Verify exact fixture bytes against `initial_state.digest`, prepare a fresh
  isolated environment for the individual trial, and honor the attached deadline.
  Interpret the fixture as data within the trusted environment adapter. Restrict
  effects and access using the runtime's normal policy and authorization.
- Enforce turn, tool-call, and currency-specific cost caps before effects, including
  zero caps. Runtime/governance limits may narrow these bounds. An adapter unable
  to guarantee bounds MUST refuse the trial before execution. Usage is returned
  in the specified currency without conversions.
- Deduplicate trial IDs in its scope and reject conflicting reuse. Teardown or
  isolate the trial's state before reporting a terminal result. Stop work on
  expiry and propagate cancellation to the runtime's execution boundary.
- Return `200` with a `Terminal` document only for a confirmed execution. It MUST
  report a runtime-owned execution ID, measured usage, and the digest of the
  initial state actually loaded. A completed trial returns `final_state` and
  `outcomes` with the allowed observable result fields. A failed trial omits them.
  Denials and failures to establish execution return a non-200 response.

The adapter must bound request bodies to 2 MiB. XP bounds terminal responses to
1 MiB and applies the same numeric token and exponent bounds as evidence ingress.
Runtime and publication adapters can be implemented independently of any specific
ThinkPixel runtime. The v1 endpoint is an adapter contract, separate from the
ThinkPixelAR API.

On a confirmed `200` receipt the authenticated adapter MAY return a single
W3C `traceparent` response header from the runtime span that handled the
identified execution. Each trial MUST have its own trace if reported. The
adapter MUST NOT echo caller trace context or substitute a trace for receipt
delivery. XP copies the validated trace and span IDs into the existing
evaluation envelope's `trace` field. Missing or invalid trace context leaves
that field absent. Sampling and export never determine evidence custody.

The [ThinkPixel reference adapter](../offline-thinkpixel.md) supports offline and replay
trials and implements one governed AR turn per trial. A trusted deployment
binding authorizes the exact scoped pipeline manifest, whole-runtime component
digest and either zero tools or one governed invocation. The binding's
tool ceiling MUST fit under the published scenario cap. The tool-enabled
binding verifies the AR start attestation, TG tool usage reported by AR, and
the post-stop Workspace artifact digest before emitting a completed receipt.
For that binding, `final_state` is the object with the single
`workspace_artifact_digest` field. A model-only binding returns an empty
final-state object and preserves the existing receipt shape.
It uses authenticated AG Run admission and AR's governed Session, Execution,
event replay, and compute release APIs.

### Timed trial receipts

A `1.3.0` trial uses purpose `offline` and requires a matching `1.3.0` terminal
receipt for either terminal status. Adapters MUST reject unsupported trial
versions before executing. The receipt MUST report `duration_ms` as a
nonnegative integer no greater than 9007199254740991.

The runtime MUST measure elapsed time on a monotonic clock for the identified
execution. Start immediately before executing the pipeline, after admission,
environment preparation and any wait to begin execution. End when the runtime
determines the terminal outcome and the pipeline has stopped executing. Include
waits during execution, such as model and tool calls. Exclude teardown,
receipt transport, and XP processing. Round any fractional millisecond up to
the next integer. Deduplication preserves the measurement for that execution.
XP validates the required duration before scoring. A missing or invalid
duration, or a receipt version mismatch, leaves the trial unconfirmed.

## Recorded tool replay

The `1.2.0` run selects a scoped immutable `recording` artifact by digest and
media type `application/vnd.thinkpixel.xp.tool-recording+json`. A recording is
at most 256 KiB and contains only reviewed synthetic, curated, or redacted data.
It binds its exact dataset snapshot digest and scenario ID under the authorized
scope. The `interactions` array is in call order. Each entry contains an
immutable `tool_id` and `tool_version`, an `arguments` JSON object, and the
recorded `response` JSON object in the runtime's tool response format. Store
the exact bytes in scoped artifact storage and keep the artifact under retention
for all referencing evaluations.

```json
{
  "schema_version": "1.2.0",
  "scope": {"organization_id": "demo", "project_id": "support", "environment_id": "test"},
  "dataset_digest": "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
  "scenario_id": "check-ticket-by-replay",
  "interactions": [
    {
      "tool_id": "ticket-lookup",
      "tool_version": "1",
      "arguments": {"ticket": "T-001"},
      "response": {"ticket_status": "resolved"}
    }
  ]
}
```

XP verifies the artifact, scope, snapshot, scenario, and that the recording
fits the scenario's tool-call ceiling before dispatch. It supplies the
reference and exact base64-encoded bytes in `recording` and
`recording_bytes_base64` on a `1.2.0` trial with purpose `replay`.
The runtime MUST verify the recording again against the authorized scope,
trial identity, and applicable tool-call ceiling. The recording grants no
access to tools or other authority. An adapter without replay support MUST
reject this version before executing.

The runtime MUST isolate the tool-response path from live providers and apply
its regular authorization and caps. The next call must match the next recorded
tool ID, version, and complete arguments by exact JSON value. A mismatch or
call after the end MUST stop replay without a response or live fallback. A
successful execution that ends before consuming the sequence also diverges.
The Go `offline/replay` package implements verification and a per-trial
playback cursor for adapters. Replay evaluates the actual isolated final state
and outcomes; historical responses do not reenact external effects.

The ThinkPixel reference adapter supports one recorded read-only interaction.
Its trusted pipeline binding pins the recording digest in addition to the
immutable runtime artifact. AR binds that digest to the governed execution
and authenticates TG’s versioned replay budget receipt before dispatch and
at close. XP accepts a replay terminal result only when AR reports the exact
digest with confirmed usage and teardown.

A `1.2.0` terminal receipt MUST echo the recording digest in
`recording_digest`. A confirmed coverage miss returns `replay_diverged`
without final state or outcomes. XP records `replay_diverged` with
`failure_code: "REPLAY_DIVERGED"` and no score, continues with remaining
trials, and exits nonzero. The evaluation target has purpose `replay` and the
evaluation artifacts include the recording reference. Unconfirmed executions
retain the same recovery rules as ordinary trials.

## Evidence and recovery

XP validates the response scope, trial and pipeline identities, uniqueness of
execution IDs across the comparison, fixture digest, and measured usage. An
inconsistent fixture or usage receipt produces a failed evaluation and stops
further dispatch. A transport error, invalid receipt identity, or a request
deadline without a terminal response is unconfirmed. XP stops dispatch and
emits no evaluation for that trial. The CLI records the trial ID durably before submitting the runtime
request. Reconcile using that ID with the runtime owner before starting a new run.
The runner never retries a trial with an unknown disposition. A confirmed
runtime failure with consistent fixture and usage evidence produces a failed
evaluation and lets the remaining trials proceed. A comparison with any failed
trial exits nonzero.

Each confirmed trial yields an ordinary v1 `Evaluation` envelope with purpose
`evaluation` and a target containing the execution purpose, dataset digest, scenario ID,
trial index, pipeline reference, and runtime-owned execution ID. No assignment,
final state, fixture, or raw runtime response enters the evidence envelope. The
operator CLI saves it before submitting it to the existing authenticated ingress.
Ingress `202` acknowledges durable custody. If custody is uncertain, replay the
exact saved envelope through that ingress with the same producer credential. The
event ID and content stay fixed across delivery retries. Only the runtime can
reconcile trial execution. Offline evidence creates no production population.

The [local comparison view](../offline.md#open-a-saved-comparison) reads the
runner's saved trial intents and evaluation envelopes. It validates each envelope
and matches it to the saved trial identity, target, and index before displaying
the evaluation. Links to the operator's trace UI use the validated correlation
from that evaluation. The report represents local evidence. Ingress custody
follows the runner's existing acknowledgment and reconciliation workflow.

## Retained trajectory summaries

With trajectory retention enabled, XP builds one
[version `1.0.0` summary](../../contracts/offline/v1/trajectory-summary-1.0.schema.json)
per trial whose terminal identity, fixture digest, and usage checks pass. This
includes confirmed runtime failures and replay divergence. Repeated trials each
get their own summary. Unconfirmed trials and inconsistent receipts produce no
summary.

The summary MUST be at most 1024 bytes. It contains the XP evaluation ID, arm,
evaluation status, and allowlisted terminal measurements for turns, tool calls,
cost, and duration when available. It MUST omit raw receipts, inputs, prompts,
tool interactions, fixture bytes, final state and outcomes, and trace payloads.
It provides aggregate trajectory information. Step-level detail remains with
the runtime.

XP MUST obtain successful immutable storage in the scoped S3 `artifacts` family
before it saves or submits the evaluation. The evaluation adds an
`ArtifactReference` in `payload.artifacts` with the exact-byte SHA-256 digest and
media type `application/vnd.thinkpixel.xp.trajectory-summary+json`, without a
locator. Replay evaluations can also reference their input recording. Readers
MUST authorize scope independently and verify the digest before exposing bytes.
The CLI also checks the summary schema, evaluation ID, and status against the
saved envelope.

With retention enabled, a failed upload stops further dispatch and leaves the
trial intent for reconciliation. No evaluation is saved or submitted for that
trial. A successful upload followed by a failure to save evidence can leave an
unreferenced summary. The [storage retention rules](storage.md#retention-and-tenant-isolation)
apply to all summaries. Keep every referenced object available for the lifetime
of its evidence. XP performs no cleanup or trial retry on failure.
