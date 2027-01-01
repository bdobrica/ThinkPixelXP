# Serving latency receipts 1.0.0

[ADR 0021](../adr/0021-assigned-serving-latency.md) defines this opt-in runtime
adapter. The [JSON schema](../../contracts/control/v1/serving-latency.schema.json)
and [control OpenAPI document](../../contracts/control/v1/openapi.json) define
the wire surface.

The XP protected owner is the trusted producer. It derives the execution ID,
purpose, and duration from a completed [stateless runtime
receipt](shadow.md#runtime-boundary) whose scope, execution, purpose, manifest,
and pipeline match its dispatch. It publishes only after the final breaker
check admits the reply. It copies the assignment ID, original snapshot ID,
experiment and version, variant, and pipeline pin from the assignment retained
by the local SDK. A request caller cannot supply those claims. Duration uses the
runtime's execution boundary in whole milliseconds, including zero. The
publisher sends no subject identity, turn input, reply, trace payload, or cost.

`POST /v1/organizations/{org}/projects/{project}/environments/{env}/serving-latency`
accepts a Receipt 1.0.0 up to 4 KiB. It requires a dedicated scoped serving
latency write credential. The receiver verifies scope, published iteration,
and the exact snapshot and variant-to-pipeline binding. The credential
authenticates the trusted owner that attests the assignment and duration.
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

Only trusted XP writers may submit receipts. They use authenticated transport,
with the existing explicit literal-loopback mode for disposable environments.
The initial owner makes bounded asynchronous attempts and can drop a receipt
on saturation, service errors, or shutdown. An unavailable telemetry receiver
does not withhold an otherwise accepted turn. Use the normal execution and
breaker records for authorization and stop decisions. Receipt data is append-only
in the XP database and requires capacity planning and backups.
