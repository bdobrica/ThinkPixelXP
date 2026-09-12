# ADR 0004: Scoped JetStream evidence and durable delivery boundaries

Status: Accepted

Date: 2026-09-12

## Context

ADRs 0001–0003 require immutable scoped evidence, local decisions, replaceable
adapters, and at-least-once delivery without double counting. The P0 backbone
precedes reference reconciliation and analytical ledger materialization.

## Decision

Transport the unchanged semantic v1 EventEnvelope over five scoped subjects:
`xp.v1.<hex-organization>.<hex-project>.<hex-environment>.<event-type>`.
Lowercase hexadecimal encodes exact ASCII IDs, including dots, without wildcard
or delimiter ambiguity. Provision one file-backed LimitsPolicy stream per scope.
Retain evidence without automatic age expiry; reject new writes at capacity,
never evict old evidence to accept new evidence. Archive/delete workflows remain
explicit future work. Development uses one replica; production requires three
replicas, verified TLS, scoped NATS permissions and backed-up durable volumes.

Use a transactional local outbox before publishing and remove queued bytes only
after a JetStream publish acknowledgement. Bound queue bytes/count and retained
identity count; return explicit backpressure without eviction or ID regeneration.
Keep scoped event and assignment fingerprints after successful publication.
Publisher retry uses bounded exponential backoff with jitter and cancellation.
The NATS message ID includes content identity: broker window deduplication is an
optimization, never the authority for conflicting-content detection.

Consumers commit into an atomic Inbox port before acknowledging. The initial
bbolt inbox retains original envelopes, separate receipt times, identity indexes,
and durable quarantine. It rejects conflicting IDs independently of broker
deduplication windows. Unknown references remain in raw evidence for subsequent
ledger reconciliation; transport acceptance is not semantic or analysis approval.
Acknowledgement and inbox commit are not distributed transactions: a lost ACK
causes harmless reprocessing. Other sinks must preserve this atomic contract.

An optional scoped HTTP ingest process authenticates outside envelope fields,
validates the published schema and local invariants, and durably enqueues before
returning 202. Producers cannot bypass the trusted ingress with broad NATS rights.
The Go outbox can also be embedded behind an application-owned authorization
boundary. It does not add a network call to Decide or claim an atomic transaction
between the existing assignment store and event submission.

## Consequences

The official nats.go client is the only new direct dependency, providing supported
JetStream publish, durable pull, acknowledgement, and management APIs. Existing
bbolt supplies local outbox/inbox transactions, with one owning process per file.
Multiple ingress owners for a scope require a shared atomic identity adapter or
explicit single-owner routing; independent spools alone cannot establish global
ingress uniqueness. The consuming inbox is the conflict gate for all publishers.

JetStream and raw inbox records are evidence, not completed analytical facts.
Reference agreement, workflow reconciliation, metric interpretation, event-time
windows and materialization stay in the next ledger task. Credentials never enter
envelopes/spools; trusted operators own auth, TLS and storage provisioning.
