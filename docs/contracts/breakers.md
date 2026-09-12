# Operational breakers 1.0.0

Normative basis: [ADR 0009](../adr/0009-operational-circuit-breakers.md).
The closed [Policy and Event schemas](../../contracts/breakers/v1/breakers.schema.json)
use `urn:thinkpixel:xp:breakers:1.0.0#/$defs/Policy` and `...#/$defs/Event`.
Readers reject unknown releases/fields. Existing semantic, snapshot, control,
ledger and statistics releases remain unchanged.

## Gate contract

A Policy binds scope, immutable policy ID, experiment/version, variant and explicit
three-letter currency label. `max_cost_per_execution`, `max_tokens_per_execution`,
`max_agent_turns`, `max_tool_calls`, `max_variant_spend_per_hour` are required integers
in `[0, 9007199254740991]`. Cost is integer micro-units of that currency; no floating
point, exchange-rate inference or implicit unlimited value is accepted.
Token reservations cover input plus output token upper bounds. An agent turn is
one agent invocation/loop iteration; a tool call is one dispatched invocation.
Retries that can consume additional resources count again. Runtime adapters must
account for internal/provider usage too, or deny work whose bound is unknown.

The trusted owner installs the policy out of band, consistent with the published
pipeline's immutable guardrail/configuration artifact. Agent/harness output cannot
install or edit it. One Repository owns all executions for the bound scoped
variant/version; split files or multiple policy identities for the same accounting
domain do not establish an aggregate limit. The bbolt adapter refuses a changed
policy or scope on reopen. No automatic policy replacement is provided.
Initial `Provision` creates the file exclusively; `Open` never creates missing
files or initializes missing state. Recovery must not fall back to provisioning.

`Reserve(ctx, Request)` is a Go integration API, not an unauthenticated wire
endpoint. Its Authorizer MUST independently authenticate scope, runtime principal,
request/execution ownership and the original production assignment's agreement
with the published experiment/version/variant. Identifiers alone are not proof.
Only a trusted operator may authorize `resume`; audit access requires its own
authorization. Credentials and billing/provider enforcement remain outside the
request. There is no permissive default Authorizer.

The runtime MUST reserve an upper bound before every protected step and before
exposure (zero usage is valid for the latter). It MUST enforce that bound, deduplicate
effects using the request identity, and abort/withhold on any error. A new attempt
with another possible billable effect uses a new request ID. A successful reserve
is not a renewable token, Run permission or assurance that no later pause occurred.
The gate cannot atomically commit a provider side effect. Already-admitted work
may be in flight when another worker trips; cancellation is cooperative.

Accepted reservations increment per-execution totals and rolling variant cost
atomically. The rolling interval is `(now-1h, now]`; a reservation exactly an hour
old expires. Refunds, negative usage, integer overflow, clock rollback, conflicting
receipt/execution identity and storage failure never produce admission. Exact
limit usage is allowed; the next positive increment trips. Missing/untrusted
resource bounds must be rejected by the runtime adapter, not represented as zero.

The first failing limit in cost/tokens/turns/tools/variant-spend order is the reason.
Receipts are retained for evaluated reservations (accepted or tripped). Immediate
denial by an existing pause/abort does not allocate a new receipt; previously
unevaluated work may be evaluated after an explicit operator resume.
A trip persists the aborted execution and variant pause alongside `trip` and
`pause` events. Subsequent work for the paused variant is denied, including retained
assignments and cached reservation retries; another variant's gate is unaffected.
No assignment, workflow pin or ITT subject is deleted or rebucketed.

`Resume(ctx, expectedTripID)` requires the current pause identity, operator authority
and a drained outbox. It appends a resume audit event, but never resets budget or
revives an aborted execution. Time passing, recovery from an outage, a snapshot
resume and successful statistics cannot resume the gate. Repeating an already
applied/stale resume returns conflict; an authorized audit read resolves a lost reply.

## Audit, abort and transport

`Audit` returns ordered retained events. Event IDs combine a SHA-256 policy digest
and monotonically increasing retained audit sequence. Events contain only scope,
policy/experiment/variant, trusted actor, stable execution/assignment IDs when
applicable, action, reason and UTC time. They contain no prompts, traces, credentials,
provider payloads or statistical estimates.

`Drain` retries the earliest pending event. Before trip publication it calls the
runtime-owned Aborter. Both abort and event publishing MUST be idempotent by event
ID, including after a lost response or restart. Failure leaves the delivery cursor
unchanged; audit is never deleted when delivered. Ordered single-owner dispatch
and resume serialization prevent stale pause delivery after a successful resume.
No remote call holds the store's admission transaction lock.

JetStream Publisher uses subject
`xp.breakers.v1.<hex-organization>.<hex-project>.<hex-environment>` and stream
`XP_BREAKERS_<sha256-of-subject>`. Its message ID includes scope stream, event ID and
body digest; conflicting content is not hidden by broker deduplication. Consumers
MUST preserve event-ID/content identity beyond the broker deduplication window.
Operational events MUST NOT be submitted to the unchanged semantic EventEnvelope
ingress or treated as production outcomes/experimental units. A publish ACK means
transport custody, not that a remote runtime has stopped.

Storage defaults are integration-selected (the guide uses 10,000 records), with a
hard 64 MiB serialized-state bound. Capacity checks retain room for trip/pause
audit before admitting new reservations; no eviction is implicit. Filesystem
quotas/backups must also account for bbolt overhead. Corruption, lost state and
clock trust are operational incidents, not reasons to bootstrap an empty budget.
