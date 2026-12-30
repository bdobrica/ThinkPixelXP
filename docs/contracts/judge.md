# Asynchronous offline model judgments

[ADR 0016](../adr/0016-asynchronous-offline-judgments.md) uses the existing
[EvaluatorDefinition and Evaluation contracts](semantics.md) and
[scoped publication API](control-plane.md). The first worker supports a single
binary rubric per synthetic offline job. Its [artifact schemas](../../contracts/offline/v1/judge-1.0.schema.json)
define the binary worker's published artifacts and trial input. See the [operator quick start](../judge.md).

## Job input and custody

The submitter supplies an exact evaluator ID/version, a saved evaluation
envelope for a completed standalone offline scenario trial in the configured
scope, and the digest of a separately retained input artifact. The input
identifies the same execution and contains the curated evidence and answer.
The submitter is responsible for matching those strings to the trial and
approving them for the configured provider. Scope and service credentials come
from operator configuration. The source envelope is an operator-supplied trial
reference. It gives the worker no provider, Run, tool, or production authority.

The scoped queue is a private local bbolt file. Submission commits a job with a
new identity and exits. A worker process resolves the exact published model
evaluator and verifies all six artifacts, plus the input, by scoped digest.
Locators are ignored. Each judge artifact is bounded to 64 KiB. Output schemas
compile without external resources and must admit at least one boolean score.

A worker atomically claims a queued job before dispatch. The queue is unlocked
during inference. A worker saves the completed or failed semantic evaluation
envelope before asking XP ingress for custody. A saved result is available even
if ingress was unavailable. Running `work` again for that job resubmits the same
event bytes to ingress and is safe after an unconfirmed acknowledgment. A
crash after claim and before save leaves a claimed job without a result because
whether the provider processed the request is unknown. A deliberate rescore
requires a new submission and produces a new evaluation ID. Keep the queue on
a local durable filesystem and back it up according to the scope's retention
policy.

## Jev adapter and evidence

The Jev adapter sends one System One `choice` question with `pass` and `fail`
criteria and the pinned model revision to the configured endpoint. It requires
the same model in the response and validates the typed choice. The worker
validates the resulting boolean against the pinned output schema. A provider
error, invalid response, or score rejected by the schema produces a failed
evaluation with a stable failure code and no score. The artifact reference
in the result contains the input digest. Evidence and traces contain neither
the submitted text nor provider credentials.

The judge makes one call under its separate evaluation credential. The first
adapter uses the [TypeSafe System One API](https://api.typesafe.ai/docs) and is
enabled only by a published binding and explicit worker configuration. The
request sends the pinned revision, question, criteria, evidence, and answer.
W3C traceparent correlates the call to the worker's client span. The external
HTTP boundary strips XP experiment context, baggage and tracestate. No runtime
or production experiment is invoked. The span and evidence use
`execution.purpose=evaluation` (the envelope field is `execution_purpose`).
The result preserves the original offline trial target and pins the exact
evaluator version. Its trace is the judge span, distinct from any runtime
trace in the source envelope. Trace export is optional and does not determine
evidence validity.
