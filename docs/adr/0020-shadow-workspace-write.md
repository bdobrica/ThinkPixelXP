# ADR 0020 — Retain an isolated candidate workspace observation

Status: Accepted

## Decision

Extend [isolated shadow turns](0018-isolated-shadow-turns.md) with an
opt-in, versioned candidate binding for one named file in a fresh Workspace.
The deployment provisions the file from an approved immutable initializer
and binds the same filename at dispatch and runtime admission. The candidate
can update its own copy using its normal runtime. It receives no serving
mounts, routes or credentials and no authority to publish that copy to the
serving system. The control alone may change serving state.

The runtime owns execution, isolation and measurement. After the candidate
stops, the runtime verifies that the Workspace contains only the approved
regular file. It reports its initial and final digests and opaque identifiers
for an operator to locate the Workspace. XP binds the observation to the
candidate's terminal receipt and saves it with the outcome and trace.

## Consequences

The normal serving endpoint still returns the control reply independently.
Only explicitly configured bindings use the new
[workspace wire release](../contracts/shadow.md#workspace-writes).
Ordinary turns retain their existing contract, and recorded comparisons keep
their original versions. The runtime manages candidate Workspace contents,
inspection authorization and retention.
