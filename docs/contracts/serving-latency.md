# Serving telemetry receipts

[ADR 0021](../adr/0021-assigned-serving-latency.md) defines this opt-in runtime
adapter and [ADR 0022](../adr/0022-assigned-serving-outcomes.md) defines outcome
collection. The [1.0.0](../../contracts/control/v1/serving-latency.schema.json),
[1.1.0](../../contracts/control/v1/serving-latency-1.1.schema.json),
[1.2.0](../../contracts/control/v1/serving-latency-1.2.schema.json), and
[1.3.0](../../contracts/control/v1/serving-latency-1.3.schema.json) schemas and
the [control OpenAPI document](../../contracts/control/v1/openapi.json) define
the wire surface.

The assignment-bound XP serving lane is the trusted producer. It derives execution details
from a validated [stateless runtime receipt](shadow.md#runtime-boundary) whose
scope, execution, purpose, manifest, and pipeline match its dispatch. It
publishes a completed receipt after accepting the reply. A protected owner's
final breaker check must also admit the reply. The producer copies the assignment ID, original snapshot ID,
experiment and version, variant, and pipeline pin from the assignment retained
by the local SDK. A request caller cannot supply those claims. Duration uses the
runtime's execution boundary in whole milliseconds, including zero. The
publisher sends no subject identity, turn input, reply, or trace payload.

[ADR 0023](../adr/0023-assignment-bound-stateless-serving.md) also permits a
dedicated stateless lane with `assignment` configuration and a pipeline that
has no JSON guardrail artifact. It uses the same assignment and publication
checks, ordinary stateless Turn and validated terminal Receipt. A wrong or
unavailable assignment withholds dispatch. It uses the existing receipt
versions and writer credential.

Receipt 1.1.0 adds optional `cost_usd_micros`. An owner configured with
`serving_latency_schema_version: "1.1.0"` copies the measured USD micros from
the same validated terminal receipt. Breaker reservations represent spending
bounds and are independent of this measurement. An explicit zero contributes
one cost measurement. An omitted cost contributes only to latency. Owners
default to 1.0.0 for compatibility with earlier receivers.

Receipt 1.2.0 adds optional `outcome` with values `completed` and `failed`. An
owner configured with `serving_latency_schema_version: "1.2.0"` copies the
validated runtime outcome. The owner retains a valid failed outcome after
returning the normal serving error. A breaker denial takes precedence over
outcome publication. Retention requires a valid terminal receipt, so transport
errors and missing or invalid receipts fall outside outcome coverage.

Receipt 1.3.0 adds optional `trace` with both `trace_id` and `span_id`. An owner configured with
`serving_latency_schema_version: "1.3.0"` copies the correlation from the
validated terminal response. The runtime span must be in the dispatched
trace and have a different span ID from the XP dispatch span. The owner
omits the field when the response has no matching runtime span. The IDs
are diagnostic references. Trace export, retention, and access are
independently managed in the trace backend.

`POST /v1/organizations/{org}/projects/{project}/environments/{env}/serving-latency`
accepts Receipt 1.0.0, 1.1.0, 1.2.0, and 1.3.0 up to 4 KiB and dispatches on the exact
`schema_version`. It requires a dedicated scoped serving latency write credential.
The receiver verifies scope, published iteration, and the exact snapshot and
variant-to-pipeline binding. The credential
authenticates the trusted owner that attests the assignment and telemetry.
Storage identity is scope and execution ID. HTTP 204 confirms retention or an
identical retry. An existing execution ID with different content or a mismatch
against a known snapshot returns 409. Unknown published references return 404.

`GET .../iterations/{experiment_id}/{version}/serving-latency` requires the
existing read credential for the scope. It returns Summary 1.0.0 with arms
ordered by variant ID, a count of retained measurements, and the arithmetic
mean duration for each measured arm. An unmeasured arm is omitted. An existing
iteration without any measurements returns an empty arm list. An unknown
iteration returns 404. The view shows zero measured executions and no mean
for an unmeasured arm. Several executions may contribute under the same retained
assignment. The counts describe deployment coverage and successful delivery,
independently of the statistical preview and ledger evidence status.

Select `?schema_version=1.1.0` to include cost in the summary. Each arm with
cost measurements has a `cost` object with its own `measured_executions` and
`total_usd_micros`. The total is an exact decimal integer string, so it remains
precise when the sum exceeds JavaScript's safe integer range. The summary omits
`cost` for arms without cost measurements. An unknown schema version returns
400. All summary versions use completed executions for latency and cost.

Select `?schema_version=1.2.0` for the same measurement aggregates and an
optional `outcomes` list ordered by variant ID. Each entry contains an arm's
`completed` and `failed` counts from retained receipts with an explicit
outcome. The view computes each arm's failure rate as failed divided by
completed plus failed. An arm without an explicit retained outcome shows zero
counts and an unavailable rate. The response omits `outcomes` if it has no
entries. The default 1.0.0 summary continues to serve completed-turn duration
across receipt versions.

`GET .../iterations/{experiment_id}/{version}/serving-executions?variant_id={variant}&outcome=completed`
requires the scoped read credential. It returns a
[Serving Execution Page 1.0.0](../../contracts/control/v1/serving-executions.schema.json)
with up to 50 matching `executions` for that arm of the published iteration.
The required `outcome` query parameter accepts `completed` or `failed`. Each
item carries `execution_id` and its saved `trace` when available. Receipts
must carry the selected outcome explicitly, as in the outcome counts.
An older receipt with an explicit outcome appears with its execution ID
and no trace. The lookup uses the original assignment and iteration pins
from the immutable receipts.

If there are more rows, pass `next_after` as `after` with the same filters to
continue in execution ID order. An unknown iteration returns 404. A valid
filter with no matching executions returns an empty list.

`GET .../iterations/{experiment_id}/{version}/serving-failures?variant_id={variant}`
continues to return Failure Page 1.3.0 with a `failures` list, using the
same execution ordering and cursor for explicitly failed receipts.

Apply `xp-control migrate` and upgrade the receiver before configuring later
receipt versions on an owner. Migration 003 adds a nullable cost column and
migration 004 adds a nullable outcome column. Stored receipt bodies retain their original
versions. Historical duration-only and duration-and-cost receipts continue to
contribute to their respective measurements. Outcome counts begin with
explicit 1.2.0 observations. Receipt 1.3.0 uses the existing JSON body for
trace correlation and the existing Summary 1.2.0 for outcome aggregates.

Only trusted XP writers may submit receipts. They use authenticated transport,
with the existing explicit literal-loopback mode for disposable environments.
The initial owner makes bounded asynchronous attempts and can drop a receipt
on saturation, service errors, or shutdown. An unavailable telemetry receiver
does not withhold an otherwise accepted turn. Use the normal execution and
breaker records for authorization and stop decisions. Receipt data is append-only
in the XP database and requires capacity planning and backups.
