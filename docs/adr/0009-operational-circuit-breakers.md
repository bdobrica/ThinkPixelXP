# ADR 0009: Durable deny-only operational circuit breakers

Status: Accepted

Date: 2026-09-12

## Decision

Add an opt-in Go exposure gate behind authorization, transactional repository,
clock, event sink and runtime cancellation ports. It is an additional operational
constraint, never Run authority, experiment inference or a replacement assignment
algorithm. A denied assigned variant is withheld, not reassigned. Immutable
assignment, pipeline and workflow identities remain unchanged.

Bind one immutable policy and one durable owner to a scoped experiment version and
variant. All its protected workers share that authority. Before each exposure or
resource-consuming step, a trusted runtime reserves conservative upper bounds on
cost, tokens, agent turns and tool calls. Limits are inclusive; a reservation that
would exceed any limit is denied before the effect and atomically records a trip,
aborted execution and latched variant exposure pause. Zero means zero budget, not
disabled. There are no refunds, retrospective billing corrections or currency
conversions in this release. Both cost limits use integer millionths of the
policy's explicit currency. Variant spend aggregates accepted reservations in the
rolling interval `(now - 60 minutes, now]`, using the trusted owner's clock.
Backward clock movement rejects admissions; clock integrity remains a deployment
responsibility. Reservations are not measurements of actual billed consumption.

Stable request IDs make delivery retries idempotent; changing their content is a
conflict. Runtime side effects also need idempotency: repeating an accepted request
is not permission for an additional effect. Pause/abort is rechecked even on an
identical retry. Runtime/provider adapters must enforce reserved bounds and stop
on any gate error. The gate cannot recall a completed or already-admitted effect.

Persist counters, receipts, pause state and append-only trip/pause/resume audit in
one transaction. Initial storage is bounded, single-owner bbolt using the existing
dependency. This operational state is authoritative for its gate, not a rebuildable
analytical cache. Preserve it across restart; do not start an independent owner,
replace the file or change policy to reset a budget. Retention and policy migration
require an explicit future protocol. Capacity exhaustion refuses new work rather
than evicting receipts or audit. Retained state and backups contain stable IDs only,
not credentials or runtime payloads.

Require a trusted operator to resume the exact current trip after pending events
have been delivered. Resume does not clear execution aborts or spend. Drain and
resume serialize so a delayed pause cannot be delivered after its resume. Ordered
at-least-once delivery aborts the offending execution before publishing its trip;
failed delivery leaves the durable outbox pending. The local exposure pause does
not depend on network availability. Runtime cancellation adapters are idempotent;
the supplied context adapter is cooperative and cannot undo side effects or
terminate an uncooperative external process.

Publish separate breaker policy/event `1.0.0` contracts. Operational events use a
separate scoped JetStream stream, not the five semantic v1 evidence channels or
ledger consumer. Retained event IDs and bytes are stable across retries; consumers
deduplicate independently of the broker's short deduplication window. A trip is
not an SRM failure, a statistical stop, a winner selection or a governance grant.

## Consequences

The initial gate is a correctness baseline for an explicitly integrated single
owner, not a distributed resource scheduler or an automatically enabled global
platform kill switch. XP control-plane snapshot APIs remain unchanged; an operator
changing a snapshot to running does not clear a latched exposure gate. Runtime
authorization and control-plane operational pauses still apply independently.

Deployments provide authenticated assignment/execution ownership checks, operator
roles, bounded provider calls, cancellation propagation, shared-owner routing,
stream provisioning/ACLs and durable operational-event consumers. No runtime or
another ThinkPixel component's database is accessed directly. No new dependency
is introduced, and no existing published schema or historical event is rewritten.
