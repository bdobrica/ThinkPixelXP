# Operational circuit breakers v1 verification

Date: 2026-09-12. Go 1.26.0 linux/amd64; Python virtual environment;
disposable local NATS 2.14.6 container.

Surface: [ADR 0009](../adr/0009-operational-circuit-breakers.md),
[contract](../contracts/breakers.md) and [integration guide](../breakers.md).
No new dependencies or historical wire migrations.

## Verification performed

- `go test -race ./breakers/... ./contracts` passed. Each resource cap trips at
  the first over-limit reservation; exact-cap reservations pass. Zero-cost exposure
  checks do not bypass a latched pause. Duplicate reservations do not double-charge;
  conflicting receipt content, negative counters, clock rollback, cancellation,
  policy/scope mismatch and capacity exhaustion fail closed.
- Twenty concurrent executions competed for ten micro-units: exactly ten succeeded,
  and the next over-budget reservation latched the variant pause. Reopening retained
  the pause and audit. The exact rolling-hour expiry boundary was checked. Explicit
  resume does not reset spend and cannot revive a tripped execution.
- Tests cover operator denial, stale resume identity, pending-delivery resume
  rejection, transport failure and lost-response retry with the same event ID/content.
  Scope-bound runtime cancellation stops the registered context, refuses cross-scope
  abort and prevents execution-ID reuse. Audit/outbox scope mismatches are rejected.
- Existing missing state, a missing file on restart, policy mutation and repeated
  provisioning cannot silently create a fresh budget. Initial provisioning and
  restart opening are distinct operations. No receipts or audit records are evicted.
- `make verify PYTHON=.venv/bin/python` passed: 25 Python tests, historical assignment
  vectors across Go/Python/Node, all Go race tests, vet and formatting.
- `make verify-nats` passed against a disposable broker. Existing semantic evidence
  scenarios still pass; separate breaker-event publishing has real JetStream ACKs,
  duplicate delivery yields one broker-visible event within the dedup window, and
  cross-scope publishing is rejected. The script stops its own temporary container;
  it does not remove development volumes or retained evidence.

## Limits

This qualifies a bounded opt-in single-owner gate, not distributed budget enforcement
or production deployment. All protected workers must use the same operational
authority and enforce conservative reserved bounds before effects. Runtime/provider
integration, assignment/execution authorization, operator identity, production TLS
and ACLs, durable downstream operational-event consumers, remote process termination,
clock integrity, backups, policy migration and retention remain deployment work.

Cooperative context cancellation cannot undo a completed effect or force-stop an
uncooperative provider. Actual invoices are not reconciled; reservations are not
statistical measurements. Broker deduplication does not replace durable event-ID
identity checks in downstream consumers. No live provider, ThinkPixelAR deployment,
distributed failover, billing integration or production kill switch was tested.

## Protected serving cost trip

On 2027-01-01, `TestServingBreakerQuickStart` built the production `xp-shadow`,
provisioned the breaker with its operator command, and ran both shell blocks
from the [serving quick start](../breakers.md#quick-start-for-one-serving-cost-trip)
verbatim. The registry, runtime, provider, credentials and scoped files were
disposable external fixtures.

- Variant A's production assignment pinned pipeline `support` version 1 and
  matched the assignment ID on the trip event.
- The runtime had a 40 USD micros cost ceiling. Its first reservation of
  10 USD micros passed. Its second reservation of 15 was denied under the
  20 USD micros breaker cap. The separate provider endpoint counted one call.
- The runtime observed cancellation on its serving request. XP returned
  HTTP 503 with the execution ID, and the operator read the matching
  `max_cost_per_execution` trip and the latched pause. The serving credential
  could not read the operator audit.
- Restarting the process reopened the same breaker store. It returned the
  same audit and withheld the next turn before runtime dispatch.

The focused acceptance, `make verify` and `make verify-shadow-browser` passed.

Qualification covers the single-owner serving integration with a disposable
provider. Governed ThinkPixelAR and LLMGW integration, outbox delivery, and
operator resume remain open for this serving lane.
