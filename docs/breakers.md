# Operational circuit breakers

The opt-in Go `breakers` package enforces all five P0 resource limits, latches a
variant exposure pause, retains audit/outbox state and requires operator resume.
See the [contract](contracts/breakers.md) and [ADR 0009](adr/0009-operational-circuit-breakers.md).
This is a single-owner integration library, not an automatically enabled runtime
service or a statistical stopping mechanism.

## Quick start for one serving cost trip

Use the release `xp-shadow`, curl, and jq. Set up a disposable stateless lane
with a runtime that supports the [protected turn contract](contracts/breakers.md#protected-serving-lane).
Publish an experiment snapshot and a pipeline for the variant assigned to the
lane's subject. Pin the subject file as the iteration's eligibility artifact
and the breaker policy file as a guardrail artifact on that pipeline. The serving
credential identifies that one subject. For this example, configure the policy
with a per-execution cap of 20 USD micros. Give the runtime its own higher cap
of 40 USD micros and a synthetic turn that attempts two model calls with upper
bounds that each fit under 20 and together exceed it. The standalone fixture
uses 10 and 15. The governed lane can use two reservations of 15 by having a
synthetic provider return a retryable failure on the first attempt. Allow the
corresponding turns and tokens so cost is the first limit exceeded.

Set `XP_SHADOW_CONFIG` to the lane's [configuration](#protected-lane-configuration).
Provision the breaker store once, then start the normal serving binary.

```sh
xp-shadow provision-breaker
xp-shadow
```

In another shell, set `SHADOW_URL` to the serving URL and point
`SERVE_TOKEN_FILE` and `INSPECT_TOKEN_FILE` at the two credential files.
Submit a turn and use its execution ID to look up the trip.

<!-- breaker-acceptance -->
```sh
status=$(curl -sS -D turn.headers -o turn.json -w '%{http_code}' \
  -H "Authorization: Bearer $(cat "$SERVE_TOKEN_FILE")" \
  -H 'Content-Type: application/json' \
  --data '{"input":"Summarize the sample ticket."}' "$SHADOW_URL/v1/turns")
test "$status" = 503
execution_id=$(awk 'tolower($1) == "x-xp-execution-id:" {gsub(/\r/, "", $2); print $2}' turn.headers)
test -n "$execution_id"
printf '%s\n' "$execution_id" > execution-id.txt
```

```sh
curl -fsS -H "Authorization: Bearer $(cat "$INSPECT_TOKEN_FILE")" \
  "$SHADOW_URL/v1/breakers/audit" > breaker-audit.json
jq -er --arg execution "$(cat execution-id.txt)" \
  '.[] | select(.action == "trip" and .execution_id == $execution) | .reason' \
  breaker-audit.json
```
<!-- /breaker-acceptance -->

Expected output is `max_cost_per_execution`. The provider log shows one call.
The runtime stops the turn and the audit also shows a variant pause. Keep the
breaker store to inspect the same events after a restart.

### Protected lane configuration

Use the usual `scope`, `registry`, `control`, and `serve_token_file` settings from
the [serving guide](shadow.md). The protected lane also requires a distinct
`inspect_token_file` for audit. Leave `candidate` and `session` unset for this
stateless lane. Add the following object to the serving configuration.

```json
{
  "breaker": {
    "policy_file": "/etc/xp/cost-policy.json",
    "snapshot_file": "/etc/xp/published-snapshot.json",
    "eligibility_file": "/etc/xp/eligible-subject.json",
    "assignment_path": "/var/lib/xp/assignments.db",
    "store_path": "/var/lib/xp/breaker.db",
    "runtime_actor_id": "serving-runtime",
    "operator_actor_id": "xp-operator"
  }
}
```

Export the snapshot from the authenticated XP registry and install it through
trusted deployment configuration. XP loads it at startup. Restart with the latest
published snapshot to apply enrollment and pause changes. The eligibility file
contains one assignment Subject such as `{"unit":"user","subject_id":"user-001"}`.
The policy uses the [v1 Policy schema](../contracts/breakers/v1/breakers.schema.json).
The `breaker.max_records` setting defaults to 10,000. The normal serving
`max_in_flight` and `request_timeout` settings bound active protected turns.
Use one owner for this scoped variant and persist both databases.

Configure the trusted runtime with the XP origin and its dedicated control
credential to reserve work on the same live turn. Scope that credential to this
runtime connection. Use TLS outside explicitly enabled literal loopback.

### Governed ThinkPixel lane

Use the [governed turn adapter](shadow.md) with a fresh artifact-backed Session,
a zero-tool AG grant, and one pinned native Responses route. Add a
`breaker` object under the adapter's `pipeline_turn` with `xp_url`,
`gateway_token_file`, and `runtime_tenant_id`. The adapter uses its existing
caller credential for the XP reservation endpoint. Install a distinct
gateway credential for `POST /v1/breakers/model-reservations` on the adapter.
Set the cleanup timeout to cover AG cancellation and the time AR needs to
confirm compute release on this substrate.

Use a dedicated LLMGW deployment and key store with `RESPONSES_API_ENABLED=true`
and set `RESPONSES_RESERVATION_ORIGIN` to the adapter's origin and
`RESPONSES_RESERVATION_TOKEN_FILE` to the gateway credential file.
Use `RESPONSES_RESERVATION_TIMEOUT` to bound the callback. Direct both AR's
model-key issuer and the sandbox's authorized model connection to this gateway.
The sandbox needs only its ordinary short-lived model key. Use separate
databases and restrict the sandbox's network to the pinned model gateway.
For the synthetic provider's HTTP 503, enable
`RESPONSES_RETRY_UNAVAILABLE=true` on this gateway. Its same-route retry needs
its own reservation before dispatch.

Run the same two shell blocks above. Verify the provider received one
inference request and the gateway denied the second. Correlate the XP execution
ID with the governed turn trace, then use its AR execution ID to read
`GET /v1/executions/{id}?include=compute_release`. For the interrupted turn,
expect a stopped execution and `compute_release_confirmed: true`.

## Integration sequence

1. Install an immutable, scoped Policy through a trusted operator/configuration
   path consistent with the published pipeline's guardrail artifact. Cost limits
   use integer millionths of the named currency (1,000,000 means one currency unit).
2. First provision with `breakers.Provision(path, policy, 10000)` using the operator
   provisioning path. On restart use `breakers.Open(path, policy, 10000)`; never
   fall back to Provision on failure. Missing state must not reset the budget. Construct
   `breakers.New(store, policy, authorizer, time.Now)`. Share this owner among **all**
   workers counted by the policy; never create a budget file per request/worker.
3. Implement Authorizer using authenticated request context. Check the production
   assignment and execution ownership against trusted runtime/XP public contracts.
   Distinguish runtime reserve, operator resume and audit-read permissions. Never
   return a trusted actor merely because one appears in a payload.
4. Before exposure and every provider/tool/agent step, call `Reserve` with a stable
   per-effect request ID and conservative resource upper bounds. Enforce provider
   output limits/pricing assumptions and stop on **every** error. Keep this gate
   in addition to ordinary runtime/governance authorization.
5. Construct a scope-bound `NewCancellations(scope)`, register runtime contexts with
   `Cancellations.Register`, and propagate those
   contexts into calls, or supply a remote/process cancellation Aborter. Run `Drain`
   repeatedly with a bounded context and backoff, even when no new events arrive.
6. Inspect `Audit` to diagnose a trip. Once delivery succeeds, an authenticated
   operator calls `Resume` with the current trip event ID. Resume never restores
   an aborted execution, discards reservations or reassigns treatment.

```go
// Within an already authenticated and independently authorized runtime boundary:
err := gate.Reserve(ctx, breakers.Request{
    RequestID: effectID, ExecutionID: executionID, AssignmentID: assignmentID,
    Usage: breakers.Usage{Cost: costUpperBoundMicros, Tokens: inputTokens + outputTokenLimit,
        AgentTurns: 1, ToolCalls: 0},
})
if err != nil {
    // Cancel/withhold this execution; do not retry by inventing a new identity.
    return err
}
// Execute the idempotent effect with enforced bounds and a cancellable context.
```

The context cancellation adapter retains at most 10,000 execution IDs for its
lifetime. It refuses ID reuse and does not kill uncooperative processes. Provider
charges can outlive an RPC; conservative reservation is not invoice reconciliation.
Hourly limits cover admission-time reservations, not arrival-time billing reports.

## JetStream delivery

Use `breakers/natsjs.Publisher{JS: js, Scope: scope}` as the Sink, reusing the
existing `backbone/natsjs.Connect` TLS/external-credential adapter. Operator
credentials provision a separate stream using the existing evidence StreamConfig
with its name replaced by `breakers/natsjs.Stream(scope)` and its subjects replaced
by `[]string{breakers/natsjs.Subject(scope)}`. Keep file storage, Limits retention,
DiscardNew, no expiry, explicit capacity, delete/purge protection, and production
replication. Verify the provisioned settings before routing protected traffic.
Runtime publishing credentials get only this scoped subject/ACK permissions, not
stream-management or operator-resume authority. No stream migration runs implicitly.

The audit itself is durable in the gate store before any publish. Receivers need
durable identity/content deduplication and scoped authorization. A remote consumer
is not the admission authority: every protected exposure still checks the gate.
The [protected lane](#quick-start-for-one-serving-cost-trip) uses authenticated
step reservations and a separate operator audit. Operational outbox delivery
and resume still need deployment integration, along with retention and migration
of breaker state. Distributed accounting, billing reconciliation and forced
remote termination remain outside the single-owner adapter.

## Verification

```sh
go test -race -count=1 -run '^TestServingBreakerQuickStart$' -v ./shadow/integration
go test -race ./breakers/...
make verify PYTHON=.venv/bin/python
make verify-nats
```

The last command uses a disposable local NATS instance for existing semantic
evidence and separate breaker-event delivery. See [verification evidence](evidence/breakers-v1.md).
