# ADR 0012: Offline comparison through an authorized runtime adapter

Status: Accepted

Date: 2026-12-29

## Decision

Use authenticated existing XP publication reads for one immutable scenario and
two immutable pipeline versions. Execute one trial per arm through the versioned
[offline runtime adapter contract](../contracts/offline.md). Keep execution
admission, isolated environment preparation, cap enforcement before effects, and
teardown with the runtime adapter. XP supplies upper bounds from the published
scenario and verifies terminal identities and usage. XP metadata grants no Run
or side-effect authority.

Bind the initial exact-JSON comparator through a published deterministic evaluator
and verified implementation, configuration, and output schema artifacts. Use
existing evaluation envelopes with standalone offline targets. The runner retains
an envelope locally before requesting ingress custody. Trial execution and evidence
publication have separate identities and retry semantics.

## Consequences

Operators can compare one scenario without enrolling production subjects or
modifying an online experiment. Runtime integrations implement the adapter using
their public authority and execution interfaces. Provider-specific execution,
fixture interpretation, replay, and repeated-trial scheduling remain outside
this slice. Historical publication and evidence formats require no migration.
