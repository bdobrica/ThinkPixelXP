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

## Quick start for two serving workers and operator resume

Start with the same disposable stateless lane and cost caps as above. Make
`Summarize the sample ticket.` attempt two calls and `Check the sample ticket.`
use one call and return `The sample ticket is open.` The standalone fixture
reserves 10 USD micros for that call. The governed lane can use the same pinned
15-micro bound for each attempt, with a retryable failure for the first prompt
and a successful response for the second. Provision the
[scoped JetStream stream](#jetstream-delivery) with separate admin credentials.
Add the following settings inside the owner's existing `breaker` object. Use
an operator-only resume token distinct from the read-only inspection token.

```json
{
  "resume_token_file": "/etc/xp/resume.token",
  "jetstream": {
    "url": "tls://nats.example.net:4222",
    "credentials_file": "/etc/xp/breaker-publisher.creds"
  }
}
```

Provision and start one owner as above. Run two more copies of `xp-shadow`,
each with its own `XP_SHADOW_CONFIG`, listener and serving token. For example,
this is worker A's configuration on a disposable loopback network. For worker
B, change `listen` and `serve_token_file`.

```json
{
  "scope": {"organization_id": "org-demo", "project_id": "project-demo", "environment_id": "test"},
  "listen": "127.0.0.1:8084",
  "allow_loopback_http": true,
  "serve_token_file": "/etc/xp/worker-a.token",
  "protected_owner": {
    "url": "http://127.0.0.1:8083",
    "token_file": "/etc/xp/owner-serve.token"
  }
}
```

Both workers target the same owner's `/v1/turns` with the owner's
subject-bound serving credential. Give that credential only to trusted workers
for this lane. Keep the runtime callback on the owner origin as above. Only the
owner opens the assignment and breaker databases and talks to the governed
runtime. Use HTTPS for cross-host serving. The worker's `request_timeout`
must cover the owner's request deadline and the network round trip.

Set `WORKER_A_URL`, `WORKER_B_URL`, and `OWNER_URL` to those origins. Set
`WORKER_A_TOKEN_FILE`, `WORKER_B_TOKEN_FILE`, `INSPECT_TOKEN_FILE`, and
`RESUME_TOKEN_FILE` to the corresponding credential files. Run both blocks in
a fresh working directory.

<!-- shared-breaker-acceptance -->
```sh
status=$(curl -sS -D trip.headers -o trip.json -w '%{http_code}' \
  -H "Authorization: Bearer $(cat "$WORKER_A_TOKEN_FILE")" \
  -H 'Content-Type: application/json' \
  --data '{"input":"Summarize the sample ticket."}' "$WORKER_A_URL/v1/turns")
test "$status" = 503
execution_id=$(awk 'tolower($1) == "x-xp-execution-id:" {gsub(/\r/, "", $2); print $2}' trip.headers)
test -n "$execution_id"
printf '%s\n' "$execution_id" > tripped-execution.txt

status=$(curl -sS -o blocked.json -w '%{http_code}' \
  -H "Authorization: Bearer $(cat "$WORKER_B_TOKEN_FILE")" \
  -H 'Content-Type: application/json' \
  --data '{"input":"Check the sample ticket."}' "$WORKER_B_URL/v1/turns")
test "$status" = 503
```

### Check circuit breaker status in the browser

After the first block, open `$OWNER_URL/breakers` in a browser. Enter the
inspection token from `INSPECT_TOKEN_FILE` and select **Check status**.
Expect **Paused** for the protected variant. The latest trip shows the cost
limit reason (`max_cost_per_execution`), the execution ID from
`tripped-execution.txt`, the trip ID, and the trip time in UTC.

Run the next block with the separate resume credential. Then check the page
again with the inspection token. Expect **Resumed** with the same trip details
and a successful reply from worker B. An owner that has never tripped shows
**Active** with no trip details.

```sh
curl -fsS -H "Authorization: Bearer $(cat "$INSPECT_TOKEN_FILE")" \
  "$OWNER_URL/v1/breakers/audit" > shared-audit.json
trip_id=$(jq -er --arg execution "$(cat tripped-execution.txt)" \
  '.[] | select(.action == "trip" and .reason == "max_cost_per_execution" and .execution_id == $execution) | .event_id' \
  shared-audit.json)
jq -n --arg trip "$trip_id" '{schema_version:"1.0.0",trip_id:$trip}' > resume.json

# The preceding trip and pause must reach JetStream before resume can succeed.
for attempt in 1 2 3 4 5; do
  status=$(curl -sS -o resume-response.txt -w '%{http_code}' \
    -H "Authorization: Bearer $(cat "$RESUME_TOKEN_FILE")" \
    -H 'Content-Type: application/json' --data @resume.json "$OWNER_URL/v1/breakers/resume")
  if [ "$status" = 204 ]; then break; fi
  test "$status" = 409
  sleep 1
done
test "$status" = 204

curl -fsS -D resumed.headers -H "Authorization: Bearer $(cat "$WORKER_B_TOKEN_FILE")" \
  -H 'Content-Type: application/json' \
  --data '{"input":"Check the sample ticket."}' "$WORKER_B_URL/v1/turns" > resumed.json
jq -er '.reply | select(. == "The sample ticket is open.")' resumed.json
```
<!-- /shared-breaker-acceptance -->

Expect one provider call before resume and one new call after it. Use the
scoped stream's consumer to inspect `trip`, `pause`, and `resume` in order.
If resume returns `409` after delivery, reread the audit to check the current
trip or resolve a previous resume whose response was lost. Resume leaves the
aborted execution and its charges in the owner store.

For a governed qualification, run the same blocks with the
[ThinkPixel lane](#governed-thinkpixel-lane) below. Check the original AG Run
and AR compute release by execution ID. The
[homelab run](evidence/breakers-v1.md#homelab-shared-breaker-and-operator-resume)
records both executions and the durable consumer's acknowledged event sequence.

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
On the owner, `breaker.jetstream` accepts `url`, `credentials_file`, `ca_file`,
`cert_file`, and `key_file` as applicable. `allow_loopback` defaults to `false`.
Enable it only for `nats://` on literal loopback. `delivery_timeout` defaults to
`5s` and bounds a drain attempt. `retry_interval` defaults to `1s` after a failed
attempt. Configure `breaker.resume_token_file` with delivery. The owner drains on
startup and after committing operational events. If it cannot deliver trip and
pause, the variant stays paused until delivery and explicit operator resume.

## Verification

```sh
go test -race -count=1 -run '^TestServingBreakerQuickStart$' -v ./shadow/integration
go test -race ./breakers/...
make verify PYTHON=.venv/bin/python
make verify-nats
XP_SHADOW_BROWSER=chromium make verify-nats
```

`make verify-nats` uses a disposable local NATS instance for semantic evidence
and the two-worker quick start, including delayed breaker-event delivery.
Set `XP_SHADOW_BROWSER` to a Chromium executable to check the status page before
and after resume in that same run. See
[verification evidence](evidence/breakers-v1.md).
