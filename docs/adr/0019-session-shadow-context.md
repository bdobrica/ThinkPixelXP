# ADR 0019 — Project one approved fact for session shadowing

Status: Accepted

## Decision

Extend [stateless shadow turns](0018-isolated-shadow-turns.md) with a dedicated
single-session binding. The session-owning serving runtime executes the
control, with its normal authorization and concurrency controls. An authorized
caller opts in per turn. The control can export one approved categorical fact
from the same pre-turn state used for execution. The fact name and permitted
values are deployment settings. Missing or ineligible context skips scheduling
after a successful control.

The candidate receives the approved fact and current input by value as text
input to the existing isolated turn workflow. It gets fresh execution authority
and state. Session identity, transcript, Workspace, and vendor state stay with
the serving runtime. The control response remains independent of the candidate,
and XP retains operational evidence with separate traces.

## Consequences

Applications can mirror an eligible session turn across different pipeline
versions without requiring either runtime to interpret the other's session
storage formats. The control runtime is responsible for input classification
and for binding the fact to the actual pre-turn state. The published
[session turn contract](../contracts/shadow.md#session-turns) defines that
boundary. Stateless callers and candidates continue to use their existing
contracts.
