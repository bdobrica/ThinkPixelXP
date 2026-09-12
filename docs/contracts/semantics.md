# ThinkPixelXP semantic contracts v1.0.0

The [JSON Schema](../../contracts/v1/semantic.schema.json) is the canonical wire
shape. This document specifies constraints requiring state or reference resolution.
MUST, MUST NOT, and SHOULD are normative requirements. Examples under
`contracts/v1/examples/` contain synthetic data only.

## Identity and scope

Every root document/envelope carries `schema_version` and `scope` containing
`organization_id`, `project_id`, and `environment_id`. All references inherit that
scope; they MUST NOT resolve outside it. Receivers MUST authenticate and authorize
scope independently of payload fields.

IDs are case-sensitive opaque ASCII strings of 1–128 characters matching the
schema. They MUST be allocated without reuse within their scope and entity kind,
remain stable, and contain no raw personal data or secrets. UUID strings are a
valid allocation choice; this contract does not require a UUID generation scheme.
Names are display text and MUST NOT be used as join keys. Versions are positive
integers, monotonically increasing per entity ID, never reused; gaps are allowed.
An immutable reference is the inherited scope plus entity ID and version.

`event_id` identifies one immutable fact across retries and transports.
`assignment_id` identifies one randomization decision, independently of event and
trace IDs. Re-delivery MUST reuse the original event ID and content. Identical
duplicate events have one effect; conflicting content for the same scoped event
ID MUST be rejected/quarantined, never last-write-wins. Assignment facts with the
same assignment ID must likewise agree. These are ingestion obligations, not a
claim that a ledger is implemented here.

Timestamps are RFC 3339 UTC strings ending in `Z`. `occurred_at` is producer event
time, not receipt time. Ingestion time is separate receiver metadata and MUST NOT
replace it. Delayed and out-of-order events are valid; unresolved references may
be held pending and MUST NOT be fabricated. Arbitrary transport arrival order
does not determine outcome order.

## Pipelines and immutable artifacts

`PipelineManifest` identifies a complete intended treatment. Its component list
covers every behavior-affecting runtime, memory, model, prompt, tool, guardrail,
policy, and application binding used by the pipeline. Component IDs MUST be unique
within a manifest. Repeated roles (for example tools) are allowed. Unused roles
need not be supplied. Each component has an immutable artifact and, when needed,
an immutable configuration artifact. Their exact bytes MUST be retained/resolvable
for historical reconstruction under the deployment's retention policy.

`ArtifactReference.digest` is `sha256:` followed by 64 lowercase hexadecimal
characters, computed over exact stored bytes; no JSON canonicalization or newline
normalization is implied. `media_type` describes those bytes. Optional `locator`
is an opaque adapter hint, never identity or authority. Tags such as `latest`,
mutable route names, and provider model aliases alone are insufficient identity.
Model artifacts MUST pin the provider/model revision and relevant route/fallback
configuration. An unavailable immutable upstream revision must be reported as a
reproducibility limitation, not silently resolved to a newer model.

Credentials, signed URLs, personal inputs, and long-lived secrets MUST NOT appear
in these documents. Execution configuration references secret *bindings*, resolved
by authorized adapters outside agent state, never secret values. Digest equality
does not authorize cross-tenant access or global deduplication.

## Experiments, iterations, and publication

`Experiment` is the stable experiment identity; its name/description may change.
`ExperimentVersion` is an immutable published iteration, with exactly two variants
for the MVP. Variant IDs MUST be distinct and allocation weights MUST sum to
10,000. A variant reference is the experiment ID, iteration, and variant ID;
variant labels have no cross-iteration identity. Pipeline references MUST resolve
to published manifests in the same scope. Eligibility is an immutable artifact;
its execution language is left to a future decision adapter.

Publishing freezes all fields of PipelineManifest, ExperimentVersion,
MetricDefinition, and EvaluatorDefinition, including names and timestamps. Any
change to their content requires a new entity version. In particular treatment,
eligibility, allocation ratio, randomization unit, or measurement changes create
a new experiment iteration. Draft editing is a control-plane concern and not
represented by these published schemas.

Pause/resume, current-iteration pointers, and enrollment traffic percentage belong
to future operational configuration, not the immutable iteration. This separates
traffic ramps from A/B allocation weights. Existing assignments MUST NOT change
variant due to an operational update. Hash encoding, salt, enrollment/ramp
algorithms, and snapshot layout are defined in the separately versioned
[assignment contract](assignment.md).

## Subjects, assignments, and workflows

`Subject.unit` is `request`, `user`, `session`, or `workflow_instance`.
`subject_id` is the application's stable opaque ID in that namespace. A trace is
not automatically a subject. An assignment MUST match the iteration's unit,
variant, and referenced pipeline. Repeated events for an assignment MUST preserve
its subject and originally assigned variant; fallbacks do not rewrite ITT groups.
`config_snapshot_id` preserves the exact local decision configuration used.
`assigned_at` is decision time; an assignment event's `occurred_at` MUST equal it.

`workflow_instance_id` identifies one application/runtime workflow across requests,
retries, and traces. A new workflow gets a new ID. For workflow-scoped assignments,
it equals `subject.subject_id` and MUST also be present on the event envelope.
WorkflowInstance records stable creation identity and an append-only set of pinned
assignments. Pins MUST contain at most one assignment per experiment, MUST NOT be
replaced or removed while the workflow continues, and retain their iteration even
after a config refresh. Other randomization scopes may be pinned to a workflow;
their subject IDs retain their own meaning. The [local SDKs](../sdk.md) retain pins
through an atomic store port. The optional Go local-store adapter provides durable
retention; applications configure its ownership and integration with the runtime.

## Evidence and execution purpose

EventEnvelope binds exactly one typed payload to a stable event ID, scope, producer,
timestamp, and execution purpose. Assignment, Exposure, Outcome, Feedback, and
Evaluation are embedded payloads; they are transported in an envelope.

| Payload | Meaning |
| --- | --- |
| Assignment | The local randomization decision, whether or not execution follows. |
| Exposure | The named point where the assigned treatment could affect execution. |
| Outcome | A measured value linked to an immutable metric and original assignment. |
| Feedback | A reported thumb (-1/+1) or numeric value in an application dimension. |
| Evaluation | A versioned measurement of a named execution and pipeline. |

Exposure MUST be emitted at the actual effect boundary, not merely at assignment
or only after success. `exposure_point` is an application-defined stable boundary
name, such as `memory.retrieval.started`. Multiple legitimate exposures are
allowed; they are not extra randomized subjects. `execution_id` identifies an
application execution independently of tracing. `realized_treatment.components`
records known actual components at that boundary (an empty list means unobserved,
not proof of compliance); optional `model_id` records the actual model revision.
Protocol deviations carry a category and non-sensitive stable reason code, with
optional affected component. Later observations are new facts/events, never edits
to earlier exposure. Fallbacks MUST retain the original assignment ID. Failed
execution and missing exposure MUST NOT remove assigned subjects from ITT.

Outcome and feedback can arrive after execution or trace completion; assignment
references suffice, so trace and execution ID are optional. A boolean value is
required for a binary Outcome metric and a finite JSON number for a continuous
one. Numeric feedback's scale is defined by the versioned consuming metric/source
contract; absence of feedback is not a negative vote. Feedback response rate must
be treated separately from conditional score.

Purposes are production (serving), shadow (suppressed candidate execution), offline
(controlled scenario), evaluation (measurement work), and replay (recorded
interaction execution). Only production evidence is eligible for the primary
online experiment population. Other purposes reuse identity without asserting
causal user effects. Referenced evidence MUST agree on execution purpose except
evaluation work, which explicitly names its target's purpose. Shadow output and
side effects remain isolated by the execution owner; XP metadata does not enforce
or authorize side effects.

Evaluation envelopes always have purpose `evaluation`. Their target records the
execution's actual purpose and pipeline; assignment is optional for standalone
offline runs. Dataset artifact, scenario ID, and zero-based trial index MUST all
be supplied together when identifying a scenario trial. Completed evaluations
have a score conforming to their evaluator's output schema; failed or
`replay_diverged` evaluations have a failure code and no score. `replay_diverged`
is the wire spelling of PLAN.md's `REPLAY_DIVERGED`: unsupported replay branches
must not receive fabricated tool responses. Model-judge traffic does not become
production assignment or exposure by evaluating a production target.

## Measurement definitions

Metrics bind source (`outcome`, `feedback`, or `evaluation`), source key, binary or
continuous type, analysis unit, aggregation, direction, assignment-relative window,
and missing-value policy. Outcome source keys are metric IDs; feedback keys are
dimensions; evaluation keys are evaluator IDs. Evaluation metrics additionally pin
an `evaluator` reference whose ID MUST equal `source_key`. Feedback and evaluation
metrics require a `source_configuration` artifact defining scale, extraction, and
explicit conversion to the metric type. Outcome metrics consume typed values
directly and forbid these extra bindings. An experiment MUST resolve its
metric references before publication and retain the corresponding immutable
source/evaluator versions in the evidence it analyzes. MVP publication MUST require
the metric analysis unit to equal the experiment randomization unit; more complex
clustered inference is deferred.

The window is `[assigned_at, assigned_at + window_seconds)`, using event time.
First deduplicate facts, then aggregate once per scoped experiment iteration,
assignment subject and assigned variant. `any` is boolean OR; `sum` and `mean`
apply to numeric values; `last` orders by occurred_at then lexical event_id for
ties. Binary `last` consumes booleans. Adapters MUST explicitly map source values
to the metric type; no implicit truthiness or conversion of failed evaluations
to zero is allowed. Empty windows with `zero` yield false/0; `missing` yields a
missing measurement while retaining the assigned subject and reporting missingness.
Late arrival may update a derived result with provenance, never the original fact.
Finalization/watermarks and estimators remain analysis implementation work.

EvaluatorDefinition pins implementation, configuration, and scalar output schema
artifacts. Model evaluators additionally require immutable judge model, prompt,
and rubric artifacts; deterministic evaluators forbid those judge fields. A judge
or rubric change requires a new evaluator version; rescoring creates new evaluation
IDs/events with that version and does not overwrite historical scores.

## Trace correlation and validation boundary

TraceCorrelation contains a nonzero 32-character lowercase hex trace ID and optional
nonzero 16-character lowercase hex span ID. A span cannot appear without its
trace. Trace sampling or missing traces cannot invalidate otherwise valid ledger
evidence. Opt-in OTel propagation and attribute emission are specified by the
separate [telemetry contract](telemetry.md); this evidence wire shape is unchanged.

Schema validation checks shape, enums, required fields, and formats (validators
MUST enable date-time format checking). Publication/ingestion MUST additionally
check the scoped references, uniqueness, sums, workflow and purpose agreement,
artifact digests, immutability, and metric-dependent value constraints above.
These checks require resolved state and are not claimed to be enforced by JSON
Schema alone. Neither schema validation nor evaluator success grants Run authority.

The [ledger implementation](ledger.md) now enforces scoped reference agreement,
separate receipt/event times and provisional analysis-unit materialization over
retained raw evidence. Its bounded initial adapter does not implement finalization,
statistical estimators, or decision-grade experiment-health approval.
