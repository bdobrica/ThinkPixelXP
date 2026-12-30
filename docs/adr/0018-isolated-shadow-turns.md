# ADR 0018: Isolated, asynchronous shadow turns

Status: Accepted

## Decision

Use an opt-in serving integration for an explicitly eligible stateless turn.
Keep both treatment bindings scoped and immutable. Schedule the candidate
independently of serving after control completion. Only the control reply
reaches the caller. Use a distinct shadow runtime credential and a deny-effects
profile that the runtime enforces under its own authority.

Keep a scoped comparison of terminal execution evidence with a distinct trace
for each arm. Keep it outside assignment, exposure and causal analysis, under
the existing [assignment](0002-deterministic-assignment.md) and
[telemetry](0006-opentelemetry.md) decisions.

## Consequences

The [turn contract](../contracts/shadow.md) gives runtime owners a narrow
integration point. XP owns mirroring and the operational comparison. Runtime
admission, write denial, provider and tool access, and measurements stay with
the execution owner. Deployment requires an isolated runtime profile. The
one-turn integration does not define mirroring for sessions or general
production traffic.
