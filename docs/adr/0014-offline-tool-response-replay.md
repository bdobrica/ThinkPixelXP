# ADR 0014: Offline replay from a scoped tool recording

Status: Accepted

## Decision

Extend [ADR 0012](0012-offline-runtime-adapter.md) and
[ADR 0013](0013-offline-repeated-trials.md) with an opt-in
[`1.2.0` replay run](../contracts/offline.md#recorded-tool-replay). Both
pipeline versions execute against independent cursors over the same immutable
recording, bound to the exact scoped dataset snapshot and scenario. XP verifies
the artifact and carries its reference, digest-verified bytes, and replay purpose
to the runtime adapter. Only a terminal receipt bound to that recording confirms
a replay trial.

The runtime owns admission, tool authorization, call budgets, and isolation
from live tools. The playback cursor consumes an ordered sequence of exact
tool versions and JSON arguments. Uncovered calls receive no response. A
successful execution that leaves a recorded interaction unused is also outside
coverage. The corresponding evaluation has status `replay_diverged`, reason
`REPLAY_DIVERGED`, and no score.

## Consequences

Operators provide reviewed recordings through scoped artifact storage. Evidence
keeps the immutable reference; it does not carry tool inputs or responses.
Existing run and terminal contracts retain their original semantics. An adapter
without replay support rejects the new trial version before execution. Provider
capture and playback routing remain with runtime integrations.
