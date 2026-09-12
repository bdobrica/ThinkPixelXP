# P0 JetStream backbone verification

Date: 2026-09-12

Implementation: [ADR 0004](../adr/0004-event-backbone.md),
[transport contract](../contracts/event-backbone.md), and
[run guide](../event-backbone.md).

## Executed checks

- Go 1.26.0; official nats.go v1.53.1 dependency and `go mod tidy`.
- `make verify PYTHON=.venv/bin/python`: 23 Python tests, historical assignment
  vector checks across Go/Python/Node.js, all Go race tests, `go vet`, and gofmt
  checks passed.
- `make verify-nats`: real NATS 2.14.6 with the checked-in JetStream development
  configuration, file storage, synchronous writes, scoped streams and consumers.
  Nine integration subtests passed under the race detector:
  - assignment arriving after its outcome, all five event kinds, delayed outcomes;
  - broker duplicate suppression, actual NAK-triggered duplicate redelivery,
    durable inbox reopen after commit-before-ACK, and unchanged identity counts;
  - event-ID and assignment-ID conflicts, invalid versions, foreign scope, and
    durable quarantine without replacing original evidence;
  - durable consumer rebinding and independent deliver-all replay;
  - sink failure leaving the message unacknowledged;
  - closed transport, retained outbox reopen, and successful recovery delivery;
  - DiscardNew capacity rejection, retained first evidence, denied purge/delete,
    and refused incompatible stream reprovisioning;
  - unsafe consumer ACK policy refused before binding;
  - quarantine failure leaving the poison message unacknowledged.
- Focused Go tests covered bounded spool/quarantine/identity receipts, concurrent
  deduplication, immutable role/scope binding, cancellation, exact original bytes,
  arbitrary-precision numeric comparison, bounded numeric expansion,
  sub-nanosecond assignment timestamp agreement, HTTP auth/scope/producer checks,
  media/size errors and backpressure.
- `make verify-postgres`: all five real PostgreSQL control-plane integration
  subtests passed after NATS's required transitive dependency upgrades.
- `docker compose config --quiet` and `bash -n scripts/test_nats.sh` passed.

Each integration script stopped and removed only its own disposable container.
Tests used synthetic evidence, temporary local stores and no production credentials.
Original semantic schemas, examples, snapshot schemas and assignment vectors were
not changed. Final staged whitespace and scope review completed before commit.

## Limits of this evidence

These checks do not exercise a production TLS/authenticated three-node cluster,
server/machine power loss, production throughput, volume backup/restore, archival,
retention deletion or multi-owner ingress. Inbox close/reopen and durable consumer
rebinding are not claimed as a broker-restart test. The development server is
loopback-exposed and unauthenticated, not production security configuration.

The raw inbox is not completed ledger materialization. Reference reconciliation,
analysis-unit facts, metric interpretation, windowing and ClickHouse remain next
P0 work. Assignment retention and event submission are not automatically atomic;
the integrating application must preserve/reconcile failed submissions or supply
a combined adapter. Local stores use one owner per file and remain subject to
their explicit capacity bounds and operator-managed durable storage.
