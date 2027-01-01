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
provider and a runtime fixture. Operational outbox delivery and operator
resume were outside this check.

## Homelab governed cost trip

On 2027-01-01 at 04:14 UTC, the [serving quick start](../breakers.md#quick-start-for-one-serving-cost-trip)
ran verbatim against disposable scope `homelab/xp/xp-phase7-4066a43c`.
The registry published variant A with a pinned breaker policy and one native
Responses route. The lane used AG `0.1.0-rc.3`, AR `v0.1.0-rc.4`, and
source-built ARM64 binaries for XP and LLMGW. The gateway source was
`ff902d9`. The AR qualification lane used SSD-backed ZFS CSI Workspace and
scratch storage.

- A zero-tool AG Run allowed 40 USD micros. XP set a 20 USD micros
  execution cap. Each request bound was 14,848 nano-USD, rounded up to
  15 USD micros for XP. LLMGW retained two lifetime reservations totalling
  29,696 nano-USD under its 40,000 nano-USD ceiling.
- The synthetic provider received one request and returned HTTP 503. LLMGW
  reserved the same-route retry separately and XP denied it before dispatch.
  The gateway returned HTTP 402 `model_reservation_denied` and disabled the
  execution key. The provider logged one inference request.
- XP returned HTTP 503 and execution ID `2CGB454QXW3H2I7OIJ7MR5UKPE`.
  The operator audit returned its `max_cost_per_execution` trip and pause.
  The trip carried assignment ID `40248699-5add-4640-b3d3-818a15fd7714`.
- AG Run `01a2cf74-6761-7750-8599-c6d93a46e0e1` ended `CANCELLED`.
  AR execution `01a2cf74-682d-791a-86d2-982254f56001` ended `FAILED`
  with `compute_release_confirmed: true`. The candidate sandbox namespace
  contained zero live Pods. Jaeger trace `ad28a8b8ecef3870929a86e68dbebb38`
  contained runtime span `95ff001d044145e4` and the matching AR child span.

The tested `xp-shadow`, governed adapter, and gateway binaries had these SHA-256
digests.

| Binary | SHA-256 |
| --- | --- |
| `xp-shadow` | `8b48257ed3b09d9943bb4301b1bdb79c8e5d24c1153c884cd7812485f12298b2` |
| `xp-offline-thinkpixel` | `c5128c05bd404f8341b49461b9c000973adaaa8fe5576571e7ad8c189ef554e2` |
| `gateway` | `c4e906af581e4cf6fab8a14553c8799c3340ce7a94b117a3bdae5b3bf1e5e200` |

ThinkPixelXP `make verify` and ThinkPixelLLMGW `make verify-go` passed.
Cleanup removed the disposable gateway and registry resources and restored the
prior AR route.

## Shared serving workers and operator resume

On 2027-01-01, `make verify-nats` ran the [two-worker quick start](../breakers.md#quick-start-for-two-serving-workers-and-operator-resume)
verbatim against three production `xp-shadow` processes and disposable JetStream.
Only the owner opened the assignment and breaker stores. The registry, runtime,
provider and all credentials were external fixtures.

- Worker A's turn reserved 10 USD micros and reached the provider once. The
  next 15-micro attempt exceeded the 20-micro execution cap. The owner canceled
  the turn and returned its execution ID with HTTP 503. Worker B also returned
  HTTP 503 while paused and sent no work to the runtime or provider.
- The owner refused resume before the stream existed. Once the stream was
  provisioned, the outbox retried the retained trip and pause. Serving, runtime,
  and inspection credentials could not resume. The operator's stale and repeated
  trips were rejected, and the current trip resumed with HTTP 204.
- Worker B's next turn returned the expected reply after one new provider call.
  Replaying an old reservation was denied. The owner store retained the original
  abort and spend, and the new execution retained the same assignment.
- The real scoped stream contained three messages matching the saved audit, in
  `trip`, `pause`, `resume` order. The broker and all lane processes were disposable.

`make verify` also passed, including the original single-owner serving quick
start.

## Homelab shared breaker and operator resume

On 2027-01-01 at 13:31 UTC, both blocks of the
[two-worker quick start](../breakers.md#quick-start-for-two-serving-workers-and-operator-resume)
ran verbatim against disposable scope `homelab/xp/xp-shared-39f57ddf`. The
[release workflow](https://github.com/bdobrica/ThinkPixelXP/actions/runs/53143709808)
verified and published `v0.1.0-rc.5` from `6486b0f` for amd64 and arm64. The
owner, both worker processes, registry and governed adapter ran as containers
in the same disposable Pod from the pinned Quay image.

```text
quay.io/bdobrica/thinkpixelxp@sha256:b9613c13869afa4d647f525b9b767e4f9ad6daaef07a68b8a74bfbe24698c72d
```

Kubernetes reported the pinned manifest and the expected arm64 image
configuration for all five containers. The lane used AG `0.1.0-rc.3`,
AR `v0.1.0-rc.4`, the LLMGW build from the earlier
[governed cost trip](#homelab-governed-cost-trip), and a synthetic Responses
provider. The gate state, JetStream file store, consumer records, and AR
Workspace and scratch used SSD-backed ZFS CSI storage.

- Worker A returned HTTP 503 with a `max_cost_per_execution` trip. The
  20-micro XP cap admitted the first 15-micro reservation. The synthetic
  provider returned HTTP 503. LLMGW's second attempt was denied before
  dispatch despite fitting within the separate 40-micro AG Run budget.
  AG cancelled the Run and AR confirmed compute release before resume.
- Worker B returned HTTP 503 while the variant was paused. The provider
  still had exactly one dispatch. The read-only inspection credential
  received 401 on resume and a stale trip ID received 409. The authorized
  operator resumed the current trip with 204.
- Worker B's next turn returned `The sample ticket is open.` after one
  new provider call. Its AG Run completed and AR confirmed compute release.
  The original AG Run stayed cancelled, the original AR execution stayed
  failed, and a reservation for its XP execution ID received 403. A repeat
  resume received 409.
- The NATS 2.14.6 broker used separate mTLS identities for stream provisioning,
  scoped publication and consumption. It rejected the publisher's attempts
  to publish outside the scoped subject or query stream and consumer state.
  The durable pull consumer `qualification` stored the three audit-matching
  events and explicitly acknowledged stream sequences 1–3 in `trip`,
  `pause`, `resume` order. Its acknowledgment floor reached 3 with no pending
  deliveries. The stream was
  `XP_BREAKERS_46c888af8be20ff289ca23201d0b6306794151d38d6ff4b0ecacd3d0982bfc05`.

| Evidence | Worker A trip | Worker B after resume |
| --- | --- | --- |
| XP execution | `C7XUVWCLUKKY7VBT6PDVUL5CP4` | `OE2MQ7I6BZ7IPGQMXNMPG5ABVF` |
| AG Run | `01a2d172-e2f3-7fca-b805-f83c4987985b` · CANCELLED | `01a2d173-88db-78a8-8573-ec80b9a2e140` · COMPLETED |
| AR execution | `01a2d172-e39f-7e2c-9726-a95f0b6ae039` · FAILED | `01a2d173-89cb-72af-9fba-c6c6b03de9ab` · SUCCEEDED |
| Jaeger trace | `2e06c186df51ff94ad440f230ab76bfa` | `3d2796b68bd20268f42e49d275e438e2` |

The trip ID was
`42ef5bb2b7d9fd56a3713440c5b59a938aab113f91ce6d0096305910738cfcfd.1`.
The disposable XP and broker resources were removed, and the previous AR
qualification route was restored. AR retained the isolated SSD-backed session
Workspaces, including one from a preflight run. Its session-close endpoint
returned HTTP 404. The local `make verify-nats` suite also passed.

## Breaker status browser acceptance

On 2027-01-01, `XP_SHADOW_BROWSER=chromium make verify-nats` ran the
[two-worker quick start](../breakers.md#quick-start-for-two-serving-workers-and-operator-resume)
against the production `xp-shadow` binary, external runtime and provider
fixtures, and disposable JetStream. The owner's status response initially
reported an active variant with no trip.

- After worker A's cost trip, Chromium showed **Paused** for the protected
  variant while delivery was pending. The reason, execution ID, trip ID and
  UTC timestamp matched the retained audit event. Worker B reached neither
  the runtime nor the provider during the pause.
- After the authenticated resume, Chromium showed **Resumed** with the same
  trip. Worker B's next request completed after one new provider call. The
  original execution remained aborted, and JetStream recorded `trip`, `pause`,
  and `resume` in order.
- The status response excluded caching, and only the inspection credential
  could read it. Both serving workers lacked the owner-only status surface.
  `make verify-shadow-browser` also passed with the shared operator assets.
