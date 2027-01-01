# Operational breakers 1.0.0

Normative basis: [ADR 0009](../adr/0009-operational-circuit-breakers.md).
The closed [Policy and Event schemas](../../contracts/breakers/v1/breakers.schema.json)
use `urn:thinkpixel:xp:breakers:1.0.0#/$defs/Policy` and `...#/$defs/Event`.
Readers reject unknown releases/fields. Existing semantic, snapshot, control,
ledger and statistics releases remain unchanged.

## Gate contract

A Policy binds scope, immutable policy ID, experiment/version, variant and explicit
three-letter currency label. `max_cost_per_execution`, `max_tokens_per_execution`,
`max_agent_turns`, `max_tool_calls`, `max_variant_spend_per_hour` are required integers
in `[0, 9007199254740991]`. Cost is integer micro-units of that currency; no floating
point, exchange-rate inference or implicit unlimited value is accepted.
Token reservations cover input plus output token upper bounds. An agent turn is
one agent invocation/loop iteration; a tool call is one dispatched invocation.
Retries that can consume additional resources count again. Runtime adapters must
account for internal/provider usage too, or deny work whose bound is unknown.

The trusted owner installs the policy out of band, consistent with the published
pipeline's immutable guardrail/configuration artifact. Agent/harness output cannot
install or edit it. One Repository owns all executions for the bound scoped
variant/version; split files or multiple policy identities for the same accounting
domain do not establish an aggregate limit. The bbolt adapter refuses a changed
policy or scope on reopen. No automatic policy replacement is provided.
Initial `Provision` creates the file exclusively; `Open` never creates missing
files or initializes missing state. Recovery must not fall back to provisioning.

`Reserve(ctx, Request)` is a Go integration API, not an unauthenticated wire
endpoint. Its Authorizer MUST independently authenticate scope, runtime principal,
request/execution ownership and the original production assignment's agreement
with the published experiment/version/variant. Identifiers alone are not proof.
Only a trusted operator may authorize `resume`; audit access requires its own
authorization. Credentials and billing/provider enforcement remain outside the
request. There is no permissive default Authorizer.

The runtime MUST reserve an upper bound before every protected step and before
exposure (zero usage is valid for the latter). It MUST enforce that bound, deduplicate
effects using the request identity, and abort/withhold on any error. A new attempt
with another possible billable effect uses a new request ID. A successful reserve
is not a renewable token, Run permission or assurance that no later pause occurred.
The gate cannot atomically commit a provider side effect. Already-admitted work
may be in flight when another worker trips; cancellation is cooperative.

Accepted reservations increment per-execution totals and rolling variant cost
atomically. The rolling interval is `(now-1h, now]`; a reservation exactly an hour
old expires. Refunds, negative usage, integer overflow, clock rollback, conflicting
receipt/execution identity and storage failure never produce admission. Exact
limit usage is allowed; the next positive increment trips. Missing/untrusted
resource bounds must be rejected by the runtime adapter, not represented as zero.

The first failing limit in cost/tokens/turns/tools/variant-spend order is the reason.
Receipts are retained for evaluated reservations (accepted or tripped). Immediate
denial by an existing pause/abort does not allocate a new receipt; previously
unevaluated work may be evaluated after an explicit operator resume.
A trip persists the aborted execution and variant pause alongside `trip` and
`pause` events. Subsequent work for the paused variant is denied, including retained
assignments and cached reservation retries; another variant's gate is unaffected.
No assignment, workflow pin or ITT subject is deleted or rebucketed.

`Resume(ctx, expectedTripID)` requires the current pause identity, operator authority
and a drained outbox. It appends a resume audit event, but never resets budget or
revives an aborted execution. Time passing, recovery from an outage, a snapshot
resume and successful statistics cannot resume the gate. Repeating an already
applied/stale resume returns conflict; an authorized audit read resolves a lost reply.

## Audit, abort and transport

`Audit` returns ordered retained events. Event IDs combine a SHA-256 policy digest
and monotonically increasing retained audit sequence. Events contain only scope,
policy/experiment/variant, trusted actor, stable execution/assignment IDs when
applicable, action, reason and UTC time. They contain no prompts, traces, credentials,
provider payloads or statistical estimates.

`Drain` retries the earliest pending event. Before trip publication it calls the
runtime-owned Aborter. Both abort and event publishing MUST be idempotent by event
ID, including after a lost response or restart. Failure leaves the delivery cursor
unchanged; audit is never deleted when delivered. Ordered single-owner dispatch
and resume serialization prevent stale pause delivery after a successful resume.
No remote call holds the store's admission transaction lock.

JetStream Publisher uses subject
`xp.breakers.v1.<hex-organization>.<hex-project>.<hex-environment>` and stream
`XP_BREAKERS_<sha256-of-subject>`. Its message ID includes scope stream, event ID and
body digest; conflicting content is not hidden by broker deduplication. Consumers
MUST preserve event-ID/content identity beyond the broker deduplication window.
Operational events MUST NOT be submitted to the unchanged semantic EventEnvelope
ingress or treated as production outcomes/experimental units. A publish ACK means
transport custody, not that a remote runtime has stopped.

Storage defaults are integration-selected (the guide uses 10,000 records), with a
hard 64 MiB serialized-state bound. Capacity checks retain room for trip/pause
audit before admitting new reservations; no eviction is implicit. Filesystem
quotas/backups must also account for bbolt overhead. Corruption, lost state and
clock trust are operational incidents, not reasons to bootstrap an empty budget.

## Protected serving lane

The optional [serving release](../../contracts/breakers/v1/serving.schema.json)
uses the normal `POST /v1/turns` serving endpoint for one stateless production
variant. The serving credential is bound to the exact Subject in an
operator-installed eligibility artifact. XP verifies the artifact digest against
the scoped published snapshot and obtains and retains the production assignment
through the local SDK. Only the assigned experiment version, variant and pipeline
matching the installed policy can run in the lane. Unassigned and differently
assigned subjects are withheld. The verified registry manifest MUST pin the
exact policy bytes as an `application/json` guardrail artifact. This lane uses
USD micro-units, consistent with stateless runtime turns.

Several lanes for one iteration may use the same published JSON
[Eligibility](../../contracts/breakers/v1/eligibility.schema.json)
artifact. In that case, `eligibility_file` supplies the exact pinned allowlist
bytes, and `subject_file` supplies the one stateless Subject bound to the
lane's serving credential. The owner checks membership before serving and still
requires the retained assignment to match its variant and pipeline. With a
single Subject as the eligibility artifact, omit `subject_file`.

The runtime receives `POST /v1/pipeline-turns` with
`urn:thinkpixel:xp:breakers-serving:1.0.0#/$defs/Turn`. Its `turn` member is
the existing stateless production Turn. The runtime verifies its existing
deployment identity, manifest, scope, cost ceiling and deadline and returns
the existing stateless Receipt. A runtime that cannot enforce this binding
MUST reject the protected envelope before effects. The lane MUST route only
to the trusted deployment configured for this contract.

Before each protected agent, model, or tool effect, the runtime calls
`POST /v1/breakers/reservations` with the serving release's `Reservation`
and the dedicated control runtime credential, using an independently configured
XP origin. The callback credential and execution ID never go to the model,
tool provider, or untrusted harness. XP authenticates the runtime principal
and binds the execution ID to the active serving request and its retained
assignment. The reservation does not carry an assignment, currency, scope,
policy, or actor claim. `step_id` is stable within that execution and identifies
one possible effect. HTTP 204 admits its bounded usage. Any other status or
transport error MUST stop the runtime before dispatch. The runtime MUST
deduplicate admitted effects, propagate turn cancellation and independently
enforce its own authorization, provider bounds, cost ceiling and deadline.

XP checks the gate before dispatch and again before returning a completed
reply. A gate error during a live reservation cancels the turn RPC.
Withheld turns return HTTP 503. Once an execution is bound to an assignment,
the response includes `X-XP-Execution-ID`. A separately authenticated
`GET /v1/breakers/audit` returns the ordered existing Event documents as a JSON
array. The audit includes the execution and assignment IDs on the trip event.
The serving and runtime credentials have no audit access.

`GET /v1/breakers/status` uses the same inspection credential and returns
the serving release's `Status` document with `Cache-Control: no-store`.
It identifies the owner's scope, experiment, iteration, and variant, and reads
the durable `paused` flag and `latest_trip` in one transaction. `latest_trip`
is the retained trip Event, including after resume, or `null` before any trip.
The route returns HTTP 401 for a wrong or missing credential, HTTP 404 on a
server without a breaker, and HTTP 503 when the state cannot be read. The
owner's `/breakers` page uses this read. Inspection carries no resume authority.

### Shared serving owner

In the opt-in `protected_owner` worker configuration, the worker authenticates
the normal `POST /v1/turns` call and forwards only the stateless Input to the
configured owner. Workers for this lane use the owner's dedicated subject-bound
serving credential. The forwarding request uses
`application/vnd.thinkpixel.xp.protected-turn.v1+json` on that same endpoint.
An owner accepts this media type only with its breaker enabled. Older servers
and servers without a gate reject it before runtime dispatch. Direct calls to
the owner with `application/json` remain supported. Forwarded work requires an
available protected owner.

The owner verifies the original assignment and dispatches the existing protected
Turn. Only the owner holds the breaker store and serves runtime callbacks,
inspection and resume. Runtime reservations retain their existing credential.
Use trusted configuration and isolate credentials by subject and scope. For a
protected request, the worker preserves the owner's execution ID and reports
HTTP 503 when the owner is unavailable.

### Operator resume and delivery

When JetStream and a dedicated resume credential are configured on the owner,
`POST /v1/breakers/resume` accepts the serving release's `Resume` document as
`application/json`. Its `trip_id` is the `event_id` of the current `trip`
in the owner's audit. The configured operator actor is recorded in the resume
event. Use the dedicated credentials to authorize inspection and resume
separately. A request returns HTTP 204
after the durable resume transaction, HTTP 409 for a stale trip, an already
applied resume or undelivered preceding events, HTTP 400 for an invalid document,
HTTP 401 for a wrong credential, and HTTP 503 on a gate failure. The owner
publishes the resume event asynchronously after committing it. It retains
pending events for delivery and retries in audit order after broker failure or
owner restart. Cancellation targets the owner's active execution context before
trip publication. The runtime still owns enforcement and remote cleanup.

## Governed model dispatch

The governed production profile of `xp-offline-thinkpixel` accepts the
protected Turn for an exact manifest containing one runtime artifact and one
JSON guardrail policy. It reserves one agent turn and uses the existing
zero-tool AG admission, AR execution, and compute release workflow. The
gateway deployment, route and workspace initializer are operator-pinned.

On the dedicated LLMGW deployment, the native Responses handler first applies
the existing exact-route, model-key, and lifetime-budget checks. It submits the
[governed reservation](../../contracts/breakers/v1/governed.schema.json) to
`POST /v1/breakers/model-reservations` on the adapter. The credential is unique
to this gateway-to-adapter connection. LLMGW takes the tenant and AR execution
IDs from the authenticated model key's issuer-owned tags. Each dispatch has a
gateway-generated UUID and sends the qualified context plus enforced output
token ceilings and the conservative nano-USD charge rounded up to USD micros.
The deployment admits only zero-tool AR budgeted keys for model calls. The
protected provider transport issues at most one request per admission and
disables redirects.
When explicitly enabled, a native HTTP 503 can trigger one retry on the same
route before response streaming begins. The retry has a fresh dispatch ID and
must pass the gateway budgets and XP reservation again.

The adapter checks the configured tenant and independently reads the AR
execution under its AR credential. The AR Run and Session must match a live
protected turn in the adapter. The adapter forwards only the bound outer XP
execution ID and resource usage to the existing XP reservation endpoint. Only
HTTP 204 admits provider transport. The model key, prompts, and provider
credentials stay outside this reservation exchange.

An unconfirmed reservation withholds dispatch. LLMGW attempts to disable the
budgeted key and records zero measured cost for that undispatched attempt.
The gateway keeps its conservative lifetime debit. For a known active turn,
XP or the adapter cancels the turn context on a gate error. The adapter uses
AG's authorized Run-cancel endpoint and polls the exact AR execution for
terminal compute release within its configured cleanup timeout. The XP serving
response can arrive before AR finishes cleanup. The governed turn span carries
the XP execution ID, AG Run ID, AR execution ID, and the cleanup confirmation
when available. Consult AR for authoritative release confirmation.
