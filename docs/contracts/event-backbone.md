# Evidence transport v1

[ADR 0004](../adr/0004-event-backbone.md) defines this delivery boundary. The
[semantic v1 envelope](../../contracts/v1/semantic.schema.json#/$defs/EventEnvelope)
remains unchanged. MUST/MUST NOT requirements below are normative.

## Scope, subjects and authority

The logical channels `xp.assignment`, `xp.exposure`, `xp.outcome`, `xp.feedback`
and `xp.evaluation` have concrete subjects:

`xp.v1.<hex-organization_id>.<hex-project_id>.<hex-environment_id>.<event_type>`

Each scope token is lowercase hexadecimal of the exact ASCII ID bytes. This is
encoding, not anonymization. Empty tokens, wildcard interpolation, Unicode
normalization, and substituting display names are forbidden. The stream name is
`XP_EVIDENCE_` plus the 64-character lowercase SHA-256 hex digest of the subject
prefix through the environment token. `backbone.Subjects` and `StreamName` provide
these mappings. Each scoped stream covers exactly five subjects, not global `xp.>`.

Scope fields MUST NOT authorize a caller. HTTP ingress binds one configured scope
and requires an authenticated write principal whose actor ID equals `producer_id`.
NATS credentials MUST restrict publishers and consumers to their assigned scopes.
Only trusted ingress publishers may publish evidence directly; applications use
authenticated ingress or an application-owned outbox/authorization adapter. A
consumer MUST verify that envelope scope and kind match the delivered subject.
Neither evidence nor a successful response grants Run authority.

## Ingestion and immutable identities

The [OpenAPI 1.0.0 contract](../../contracts/events/v1/openapi.json) exposes
`POST /v1/events`, with `application/json` and a maximum 262144-byte envelope.
Transport resource limits also cap numeric token length at 4096 characters and
decimal exponents to the inclusive range -4096 through 4096 before schema
validation, preventing short numeric tokens from expanding without bound.
It rejects missing event IDs, unknown schema releases/kinds/fields, malformed
timestamps, duplicate JSON members, invalid Unicode, mismatched assignment event
times, missing workflow-scoped assignment identity, and duplicate realized
component IDs. Errors never echo envelopes or credentials.

`202` means durable local outbox custody (including an identical previous submit),
not broker receipt or completed ledger validation. `409` means immutable identity
conflict. `503` means local capacity/storage is unavailable; retry the original
event unchanged. A lost HTTP response has the same retry rule. Other 4xx responses
require correcting the request, not blind retries. Do not correct an accepted
event in place: publish a new fact with a new event ID where semantics permit.

The first scoped event ID binds its entire JSON value. Identity comparison ignores
object key order and insignificant whitespace, compares numbers exactly as
rationals, and preserves string/array order and types. It does not normalize
timestamps, identifiers or Unicode strings. Original bytes remain stored. An
assignment ID also binds the assignment payload and execution purpose independently
of its event ID. Another event ID cannot overwrite that assignment. Matching
assignment facts in separate events remain separate transport records; the
[ledger](ledger.md) materializes a single assignment effect.

One scope has one owning ingress identity store in this initial adapter. Scaling
ingress needs single-owner routing or a shared atomic identity implementation,
not independent spools that pretend to share uniqueness. Each consuming inbox
independently rejects conflicts even across ingress producers and broker windows.

## Delivery and retention

| Boundary | Completion condition | Failure behavior |
| --- | --- | --- |
| Local outbox | Atomic durable event/assignment receipt and queued record | Explicit rejection on capacity/storage failure; no eviction |
| JetStream publisher | Publish ACK from the expected scoped stream | Same bytes and message ID retained and retried |
| Consumer inbox | Atomic raw record and identity index, or durable quarantine | No ACK on storage/capacity failure |
| Confirmed consumer ACK | Server confirms `DoubleAck` | Redelivery safely repeats the inbox transaction |

The stream uses file storage, LimitsPolicy, DiscardNew, no automatic age expiry,
no per-subject eviction, a two-minute duplicate window, denied message deletion
and purge, and no rollup/TTL. Development defaults to 1 GiB per scoped stream and
one replica; production uses three replicas. Limits reject new evidence rather
than erase old evidence. Admin stream deletion/retention changes remain privileged
operations: no client option can protect against a malicious administrator.

The broker message ID binds scoped event ID **and content fingerprint**. This
prevents the broker dedup window from silently concealing conflicting content;
window dedup is an optimization, not global uniqueness. Consumers use durable
pull subscriptions, deliver-all replay, explicit ACKs, 30-second ACK wait,
unlimited redelivery attempts, 128 pending ACKs, bounded one-message fetches, and
no inactive-consumer expiry. Consumer ACKs do not remove stream evidence.

The publisher uses a five-second attempt timeout and retries indefinitely with
250ms–30s capped exponential backoff and half-to-full jitter. Cancellation leaves
queued facts intact. No in-memory NATS reconnect buffer substitutes for the outbox.

The default outbox limits are 64 MiB of serialized records, 10,000 queued records,
and 1,000,000 lifetime event identity receipts. Successful publication frees queued
payload storage but retains identity fingerprints, without automatic TTL. Default
inbox limits are 1 GiB and 1,000,000 records/identities; quarantine counts toward
the same byte/record limits. Bounds account for serialized record bytes (including
base64), not just event bytes. bbolt pages/indexes/free space add filesystem
overhead; operators MUST also provision a disk quota and headroom. One process
owns each file, shared by concurrent local goroutines. Store role and scope are
persistently bound and cannot be changed when reopening a file.

At any limit, alert and stop accepting additional evidence; never claim successful
delivery, silently evict, or manufacture new IDs. The repository does not yet
automate evidence archival, expiration, receipt compaction, or deletion. Until a
verified archival/retention workflow exists, retain stream volumes and inboxes;
capacity increases require an explicit operator-reviewed change. Production
retention must cover experiment history, delayed outcomes and required replay.

## Pending ledger validation

Raw accepted records preserve separate receiver `received_at` metadata and exact
producer `occurred_at`, optional trace/span IDs, fallback data and references.
Missing assignments/definitions do not cause a fabricated reference or dropped
outcome. `Store.Get` and paginated `Scan` expose retained envelopes for subsequent
reconciliation. Their lexical event-ID order is NOT event-time order.

No inbox record is automatically analysis-ready, even when the referenced assignment
has arrived. The separate [ledger reconciler](ledger.md) now validates published
iteration/pipeline, workflow, purpose and metric/evaluator agreement and persists
provisional analysis-unit projections with exact event-time aggregation. Raw receipt
and semantic approval remain separate. Poison or conflicting deliveries enter durable
quarantine before ACK; if quarantine cannot commit, they remain unacknowledged.

## Compatibility

This is a new transport binding, not a semantic schema revision. Original v1
fixtures and readers remain unchanged. There was no previously implemented
unscoped NATS subject deployment to migrate. No publisher rewrites historical
wire bytes. The local store format is version-bound; migration must preserve raw
records and immutable identity receipts rather than reinitialize occupied files.
