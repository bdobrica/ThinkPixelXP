# XP telemetry conventions and propagation 1.0.0

This contract implements [ADR 0006](../adr/0006-opentelemetry.md). The independently
versioned [context schema](../../contracts/telemetry/v1/context.schema.json) is
`urn:thinkpixel:xp:telemetry-context:1.0.0`. MUST and MUST NOT are normative here.

## Attributes

These are **XP-owned conventions**, not a claim that OpenTelemetry standardized
the `experiment.*`, `pipeline.*` or `execution.*` namespaces. Applications MUST
avoid assigning incompatible meanings to these keys on XP execution spans.

| Span attribute | OTel type | Meaning |
| --- | --- | --- |
| `xp.schema_version` | string | `1.0.0`, this convention release |
| `xp.organization_id` | string | Assignment scope |
| `xp.project_id` | string | Assignment scope |
| `xp.environment_id` | string | Assignment scope |
| `experiment.id` | string | Stable experiment ID |
| `experiment.version` | int64 | Immutable iteration version |
| `experiment.variant` | string | Originally assigned variant ID |
| `experiment.assignment_id` | string | Retained assignment ID, independent of tracing |
| `pipeline.id` | string | Originally assigned pipeline ID |
| `pipeline.version` | int64 | Originally assigned pipeline version |
| `execution.purpose` | string | production, shadow, offline, evaluation or replay |
| `workflow_instance.id` | string, optional | Unchanged runtime-owned workflow ID |

All IDs obey semantic v1 identity rules, including no PII or secrets. Versions
are positive integers through 2147483647. Subject IDs, inputs/outputs, artifact
locators, credentials and display names MUST NOT be copied into this context.
High-cardinality IDs are span attributes, not suggested metric dimensions.

The adapter annotates the current span explicitly, not every span globally. Start
a separate span when assignment, scope, workflow or execution purpose changes;
do not relabel a production span as evaluator work. For evaluation, purpose denotes
the work executing, not its target. Fallback MUST NOT rewrite the original
assignment or intended pipeline attributes; actual execution remains in exposure
`realized_treatment` and evaluation target evidence. Standalone executions without
assignments need no experiment context and may set pipeline/purpose attributes
directly using the exported keys.

## HTTP propagation

`X-ThinkPixel-XP-Context` contains exactly one unpadded, strict base64url encoding
of a UTF-8 JSON context document. Maximum encoded size is 4096 ASCII bytes.
Writers use compact JSON; property order is not identity. Receivers reject malformed
encoding/JSON, duplicate JSON keys, duplicate HTTP values (case-insensitively),
unknown fields/releases, invalid IDs/types and scope mismatches. Optional workflow
identity is omitted, never null. This format is not signed and conveys no authority.

Required decoded fields are `schema_version`, `scope`, `experiment_id`,
`experiment_version`, `variant_id`, `assignment_id`, `pipeline`, and
`execution_purpose`. `workflow_instance_id` is optional. The pipeline object uses
the unchanged semantic v1 PipelineReference. Trace/span IDs are deliberately not
duplicated in this header: use W3C `traceparent`/`tracestate` separately.

Only independently authenticated/authorized internal hops may opt into injection
or extraction. The scope argument MUST come from the authorization boundary, not
the received header. Receiving a valid context MUST NOT perform a decision, create
a workflow pin, authorize a Run or bypass reference reconciliation. Missing or
invalid XP headers clear inherited XP metadata; failed extraction returns a generic
error without echoing the input. Invalid diagnostic metadata need not fail business
execution: the caller can continue without it. No implicit baggage propagation is
performed. Standard trace propagation without XP can use OTel TraceContext directly.

Third-party HTTP calls MUST strip this XP header by default. The supplied
`ExternalTransport` also strips **all** baggage and tracestate, including their
in-memory context counterparts, while retaining traceparent. It clones each request
and handles redirect hops without mutating caller-owned values. Place it outside
trusted instrumentation/base transports so they receive only sanitized context.
Do not inject XP again below this boundary. Explicit internal injection must be
restricted to authorized destinations and must not be carried by an unrestricted
redirect-following client; disable redirects or reauthorize/sanitize every hop.
Other protocols need equivalent integration-owned boundary adapters.

## Evidence and drill-down

`Correlation(ctx)` returns the existing semantic TraceCorrelation shape, or nil
when no valid trace/span context exists. Sampling/recording/export success MUST
NOT gate event generation or assignment retention. Application integrations copy
correlation at the evidence's actual execution boundary; delayed outcomes need
only their original assignment reference and MUST NOT invent a trace.

`ledger.TraceAssignments` scans the existing bounded projection for a separately
authorized scope and nonzero lowercase trace ID. It follows only valid facts to
valid assignment facts, deduplicates assignment IDs and returns them sorted.
A trace can link multiple assignments; it is not a unique subject identity. Missing,
pending or rejected links return no match, not a fabricated assignment. A lookup
does not change projections or unit weights. A trace backend is not required for
this correlation; interactive analytical queries and retained traces are separate
ClickHouse/UI work.
