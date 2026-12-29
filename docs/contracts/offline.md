# Offline comparison

The [1.0.0 schema](../../contracts/offline/v1/offline.schema.json) defines
`Run`, `Trial`, and `Terminal`. The
[1.1.0 schema](../../contracts/offline/v1/offline-1.1.schema.json) adds
repeated-trial `Run` and `Trial` versions. Both use the same `1.0.0` terminal
receipt and evaluation envelope. The existing dataset and registry releases
supply the published inputs. MUST and MUST NOT are normative.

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

The [ThinkPixel reference adapter](../offline-thinkpixel.md) supports both trial
versions and implements one governed AR turn per trial. A trusted deployment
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
`evaluation` and an `offline` target containing the dataset digest, scenario ID,
trial index, pipeline reference, and runtime-owned execution ID. No assignment,
final state, fixture, or raw runtime response enters the evidence envelope. The
operator CLI saves it before submitting it to the existing authenticated ingress.
Ingress `202` acknowledges durable custody. If custody is uncertain, replay the
exact saved envelope through that ingress with the same producer credential. The
event ID and content stay fixed across delivery retries. Only the runtime can
reconcile trial execution. Offline evidence creates no production population.
