# Deterministic assignment 1.0.0

This specification defines `xp-sha256-v1` and the independently versioned
[DecisionSnapshot schema](../../contracts/assignment/v1/snapshot.schema.json).
It builds on [semantic contracts 1.0.0](semantics.md) without changing that release.
MUST and MUST NOT are normative. SDK entry points are documented in
[the SDK guide](../sdk.md).

## Hashing

`F(s1, ..., sn)` concatenates each string's UTF-8 bytes preceded by its byte length
as an unsigned four-byte big-endian integer. There is no delimiter, terminator,
field count, Unicode normalization, or implicit whitespace/case conversion.
All identity strings use the existing ASCII ID contract. Version integers are
encoded as base-10 strings without leading zeros or signs.

For scope O/P/E, experiment X, iteration V, randomization unit U and subject S:

```text
salt_input = F("thinkpixel.xp.assignment.v1", O, P, E, X, decimal(V))
salt = lowercase_hex(SHA256(salt_input))
enrollment_input = F("enrollment", salt, U, S)
variant_input = F("variant", salt, U, S)
```

For each digest D, read its first four bytes as an unsigned big-endian integer N.
Its bucket is `floor(N * 10000 / 4294967296)`, in `[0, 10000)`. Implementations
MUST use exact integer arithmetic (the product also fits JavaScript's safe integer
range). Do not use signed conversion, floating-point fractions, or modulo mapping.

Sort the two variants by ascending ASCII `variant_id`. Their positive integer
weights MUST sum to 10000. Choose the first variant whose cumulative weight is
strictly greater than the variant bucket. A bucket exactly on a boundary belongs
to the next variant. Enrollment is independently `enrollment_bucket < traffic_basis_points`.
Snapshot IDs/revisions, traffic, names, request timestamps, workflow correlation,
and pipeline labels are not hash inputs. Scope, experiment, iteration, unit, and
subject are. Changing an immutable allocation requires a new iteration.

## Snapshots and refresh

DecisionSnapshot has its own schema version `1.0.0` and schema ID
`urn:thinkpixel:xp:assignment-snapshot:1.0.0`. Its experiments are projections of
published ExperimentVersion records: experiment ID/version, randomization unit,
eligibility artifact, and complete variants. Publishers MUST verify the projection
against same-scope published records and retain the snapshot for reconstruction.
`state` (`running`/`paused`) and integer `traffic_basis_points` (0–10000) are
operational fields outside immutable treatment identity.

Snapshot ID is an immutable scoped ID. Revision is a positive, strictly increasing
integer per scope (maximum 2147483647). Experiment IDs are unique within a snapshot;
an empty experiment list disables all new decisions in that scope. SDKs bind to
one caller-authorized scope and accept only the exact supported schema and algorithm.
All fields are closed and validated without coercion; integer-valued JSON numbers
are accepted. Text must contain valid Unicode scalar values (no unpaired surrogate
escapes). Existing semantic schema references resolve locally, not over HTTP.

Refresh validates a complete candidate before atomically replacing local state.
An identical repeat of the current revision is a no-op success; conflicting content
at that revision, reused snapshot IDs, older revisions, foreign scopes, malformed
records, and observed edits to the same iteration are rejected. Experiment iteration
numbers MUST NOT roll back, including after removal/reintroduction. The SDK retains
observed iteration definitions for its lifetime to check this. Historical
validation across process restarts is the publisher/trusted bootstrap adapter's
responsibility. Reordering variants does not affect treatment selection.

`refresh_from`/`refreshFrom` invokes a supplied loader outside decision execution.
Loader failure or rejection leaves the last valid snapshot untouched. Snapshot
input/output are copied so callers cannot mutate accepted state. There is no
automatic expiry: during outages serving uses last-known-good configuration until
an explicit valid update arrives. A cold SDK returns `no_config` and leaves normal
application serving to the caller. A cache is not authorization. Authentication,
signature verification, polling, ETags, disk cache, and publication are adapter or
control-plane responsibilities. The [Go control-plane adapters](../control-plane.md)
now provide authenticated polling, ETag refresh, HMAC-protected caching, and
publication without changing this snapshot contract or the core decision engines.

## Decision and retention

`decide` accepts an experiment ID, Subject, execution purpose, and optional workflow
ID. It returns a local result with `status` and, only for `assigned`, an immutable
v1 Assignment payload. It neither emits exposure nor executes the pipeline.

Decision order:

1. Validate caller IDs, scope-bound SDK inputs, and known purpose. Non-production
   purposes return `excluded_purpose` without touching eligibility or assignment state.
2. Require a snapshot and configured experiment (`no_config`/`not_configured`).
   A paused experiment returns `paused`, including for previously assigned subjects.
3. Atomically resolve an existing workflow pin first, then an existing
   iteration/subject assignment. Existing facts are returned unchanged, bypassing
   eligibility and enrollment. A supplied subject must agree with a workflow pin;
   identity mismatch is an error, not a new assignment. This permits an old workflow
   pin even if a later iteration changes the randomization unit.
4. For a new assignment, require the current iteration's randomization unit;
   workflow-scoped subjects require a matching workflow ID. Evaluate eligibility
   through the local adapter for the immutable eligibility artifact. Only literal
   boolean true enrolls; false yields `ineligible`, exceptions/non-booleans yield
   `eligibility_error`.
5. Apply the enrollment threshold (`not_enrolled` otherwise), choose a variant,
   and atomically retain a new assignment and any workflow pin before returning it.
   Assignment IDs are fresh opaque UUIDs by default, not subject hashes. Injected
   ID/clock providers must produce valid IDs/UTC timestamps. Retries return the
   original ID, assigned_at, pipeline, and config_snapshot_id.

Storage failures and subject conflicts with retained pins/current iterations
return `state_error` with no assignment; invalid standalone input shapes/IDs
raise an error. Applications MUST NOT invent an experimental assignment from a
non-assigned result. Statuses do not grant runtime authorization or permission to
expose a treatment. Pause cannot recall an already executing run, and outages may
delay receipt of pauses.

The store's `resolve(scope, experiment, subject, workflow_id, create)` operation
MUST be atomic: return the existing fact/pin or call `create` and commit its new
fact/pin together. It MUST not overwrite facts, share them across scopes, or reuse
an assignment ID for different facts. It MUST validate subject agreement for an
existing pin before returning it. Pin keys are scope/workflow/experiment; fact keys
are scope/experiment/iteration/unit/subject. The provided in-memory adapters implement
these rules and return copies. Python serializes store operations with a lock;
Go also serializes store operations with a mutex; Node.js operations are synchronous.
A shared durable adapter is required for
cross-process consistency and restart-surviving pins; it must coordinate with the
ledger and retain facts for the needed experiment/workflow lifetime.

Increasing traffic only adds subjects; decreasing traffic does not evict retained
assignments. Re-enrollment without retained state still selects the same variant
within an iteration, but cannot reconstruct original assignment facts or workflow
pins. Use pause to suppress all decisions; resume retains original assignments.
Starting a new iteration may change assignment for new work, while retained
workflow pins keep the old iteration. Request/session IDs are supplied by the
application and must remain stable for the intended retry/session lifetime.

## Compatibility and conformance

The original semantic schema and its fixtures remain unchanged. Snapshot readers
explicitly opt into this separate contract; existing readers need no migration.
The [compatibility policy](compatibility.md) applies independently to its releases.
Changing hash inputs, bucket mapping, or assignment semantics requires a new
algorithm ID and contract/ADR decision; it MUST NOT silently change an existing
iteration. Unknown algorithms are rejected, never guessed.

Golden vectors include salt/hash bytes and expected buckets/treatments. They are
generated by a standalone standard-library script, independently of either SDK,
and committed for future implementations. Lifecycle tests cover manual ramps,
pause/resume, workflow pins, invalid refreshes, and agreement across Go, Python,
and Node.js. Go concurrency tests also run under the race detector.
