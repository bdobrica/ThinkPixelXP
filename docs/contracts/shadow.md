# Shadow turns

A scoped serving adapter runs the configured control for an approved input.
On a completed control turn, it can schedule one candidate turn in the
background, subject to a local concurrency limit. The serving reply contains
only the control reply. Saturation skips the candidate. The shadow workflow stays
outside online assignment and exposure.

The optional [protected serving lane](breakers.md#protected-serving-lane) uses
the same serving entry point for one stateless production variant. It retains
its production assignment and requires the protected runtime envelope.

## Runtime boundary

The stateless runtimes accept `POST /v1/pipeline-turns` with a
[Turn](../../contracts/shadow/v1/shadow.schema.json) and return HTTP 200 with a
terminal Receipt. The authoritative execution profile authenticates the
deployment credential and independently verifies scope, purpose, pipeline
version and exact published manifest digest. The execution ID binds the receipt
to its request. It is an opaque request identity, not an authorization token.

A shadow credential MUST only admit a shadow execution. It MUST NOT carry
serving-user credentials, mount serving state writable, or grant tool,
network, storage, or other authority to mutate serving business state. The
runtime MUST enforce `side_effect_policy=deny` before effects, including
fallbacks. A runtime unable to provide this profile MUST reject the request.
The `runtime_authorized` control policy means the runtime applies its ordinary
authorization. Both profiles MUST enforce their own limits and the requested
deadline and USD-micro cost ceiling before work or effects, using the stricter
limits. The purpose, scope, cost ceiling and policy fields do not grant rights.

The normalized request contains only the approved input string and versioned
execution metadata. The adapter forwards no incoming credentials, request
identifiers, baggage, or other user headers. Operators scope admission to
approved input classes using the serving credential. Restrict both runtime
origins and tokens to the configured scope and profile.

The runtime measures elapsed milliseconds from pipeline start through its
terminal outcome, rounded upward, and reports total measured USD micros.
It returns the execution span's W3C `traceparent` response header when
available and marks the span with the request's `execution.purpose`. Control
and candidate receive separate trace roots. The adapter links the candidate
dispatch span to the control trace. Only a runtime span in the expected
trace contributes correlation to the saved comparison, independently of
export or sampling success.

The [ThinkPixel binding](../shadow.md#use-governed-thinkpixel-serving) accepts
one configured purpose and published pipeline per adapter instance. It uses
the lesser of the request and deployment ceilings to request a pinned AG Run.
The default grant has zero tools. The
[tool diagnostics profile](#candidate-diagnostics) permits one scoped read
in the candidate Run. AR independently verifies the grant and starting artifact
before it runs the pipeline in a fresh Session. Terminal usage comes from the
bound AR event stream and requires confirmed compute release. The receipt refers
to the runtime adapter's purpose-marked turn span with the normal AR
execution-create span beneath it. The candidate deployment owns its restricted
network and storage policies and uses no serving credentials.

## Workspace writes

The opt-in [1.1.0 workspace release](../../contracts/shadow/v1/workspace.schema.json)
uses the same endpoints. The control Turn and Receipt stay on 1.0.0.
The candidate Turn declares `workspace_write_file`, the one regular file
approved for observation. The runtime MUST match that basename to its own
deployment binding before executing. The request keeps
`execution_purpose=shadow` and `side_effect_policy=deny`. It grants no tool
authority or authority against serving state.

The runtime MUST start from an approved immutable file in a fresh isolated
Workspace. It MUST enforce the existing deny-effects profile for serving
state, including storage, network and fallback paths. The candidate can
update the approved file in its own Workspace through ordinary sandbox-local
capabilities. At the terminal boundary the runtime MUST check the stopped
Workspace contains only that regular file. It MUST refuse to confirm success
if it cannot observe that file or confirm compute release. A runtime that
does not support the release rejects the Turn.

A completed Receipt includes `workspace` with `session_id`, `workspace_id`,
`file`, and SHA-256 `initial_digest` and `final_digest` of the file bytes.
Matching digests describe the same initial and final bytes. The identifiers
are scoped runtime locators for operator inspection. The runtime's normal
storage access policy still applies. Failed Receipts omit the observation.
XP validates the release, request identity and approved filename before
recording it as `candidate.workspace` in a 1.1.0 Comparison. Failed or
unconfirmed comparisons omit the observation. File bytes and reply text stay
out of comparison evidence and trace attributes.

## Candidate diagnostics

The opt-in [1.2.0 diagnostics release](../../contracts/shadow/v1/diagnostics.schema.json)
uses the same Turn endpoint and terminal identity checks. The control keeps
its 1.0.0 Receipt. The candidate must support 1.2.0 and enforce the same
shadow `deny` profile, deadline, and cost ceiling. If the Turn includes
`workspace_write_file`, the candidate also applies the Workspace rules above
and reports the matching observation upon completion.

A confirmed Receipt includes `diagnostics` with up to 32 ordered `events`
and a `truncated` boolean. Set `truncated` when additional eligible events
were omitted. Use an empty list and `truncated: false` when none occurred.
Report these events from trusted runtime observations of the bound execution.

| `kind` | Evidence |
| --- | --- |
| `model_fallback` | `from_route`, the different `to_route` actually dispatched, and a bounded `reason` such as `provider_unavailable`. The runtime and gateway own fallback authorization and dispatch. Total measured cost and duration include all attempts. |
| `tool` | `tool_id` and the runtime's `outcome` for the attempted call, `completed`, `denied`, or `failed`. A denied call has no provider dispatch. |
| `guardrail` | `policy_id`, the policy evaluation `stage`, and the `decision` (`allow`, `block`, `redact`, or `monitor`). The protecting service owns enforcement. |

Route, tool, and policy IDs are stable, deployment-approved aliases. Omit
provider error text, arguments, URLs, credentials, tool results, prompts, and
raw findings. Neither the Turn release nor any event grants new authority.
See the [example Turn](../../contracts/shadow/v1/examples/diagnostics-turn.json)
and [example Receipt](../../contracts/shadow/v1/examples/diagnostics-receipt.json).

XP saves events as `candidate.diagnostics` alongside the outcome, cost,
duration, and existing trace correlation in a 1.2.0 Comparison. Failed
terminal Receipts can include events. An invalid or missing Receipt produces
`unconfirmed` without diagnostics. A missing trace correlation is independent
of receipt validation. Previously recorded comparisons keep their version.

The governed adapter can opt into this receipt for a pinned, zero-tool
fallback profile. It verifies the primary and backup in the terminal AR
`model_fallback` receipt and requires confirmed measured cost and compute
release for the same execution. The authenticated gateway measurements define
the reported alternate dispatches.

For one governed live tool, set `tool_calls: 1` on the shadow adapter's
pipeline binding and configure its `pipeline_turn` as follows.

```json
{
  "purpose": "shadow",
  "timeout": "215s",
  "max_cost_micros": 40,
  "tool_diagnostics": {
    "tool_id": "github.pull.get",
    "tool_version": "1.0.1",
    "tool_alias": "read-ticket",
    "policy": "application/ticket-tool@1",
    "policy_alias": "ticket-tool-policy"
  }
}
```

Give the candidate its own Run, first-generation Workspace, and
network access to a scoped TG instance. AG must authorize the pinned read-only
tool. TG closes the one-call slot and supplies a trusted, Run-bound
`tool_diagnostics` 1.0.0 receipt to AR. TG evaluates the pinned GR policy
after AG authorization and before tool credential resolution. A block yields
a `guardrail` event followed by a `tool` event with outcome `denied`.
An unused slot yields an empty event list. A tool rejected by AG can yield a
tool denial without a GR evaluation.

XP requires the terminal AR receipt for the same Run, a confirming tool count,
the exact pinned tool and policy for any reported evaluation, measured cost,
and compute release. XP exposes the configured aliases in the comparison and
trace. In this profile the deployment configures tool diagnostics on its own
lane. Configure the fallback and scoped Workspace write profiles separately.

## Session turns

The [session extension](../../contracts/shadow/v1/session.schema.json) applies
when the serving deployment binds one session ID, one categorical fact name,
and an allowlist of values. `POST /v1/turns` then accepts an optional
`shadow: true` to request mirroring. The serving credential must be authorized
for that session and for copying eligible input. The caller cannot select a
session or submit prior context.

The same coordinator submits a versioned `SessionTurn` to the control
application at `POST /v1/session-turns`. Its `turn` is the production Turn
defined above. The control MUST authorize the caller, session and turn, then
use its normal session execution and write path. It returns HTTP 200 with a
`SessionReceipt` envelope and the same terminal receipt and trace header
rules. The session ID and receipt identity MUST match the request.

When `shadow_requested` is true, the control MAY include `prior_context` as a
single-member object (for example `{"ticket_region":"west"}`). It MUST come
from the state immediately preceding the bound execution. The session owner
MUST establish that both the current input and exported fact are approved
for this candidate. It omits the projection when approval or a consistent
pre-turn snapshot is unavailable. Raw transcripts, state handles, credentials,
files, tool results and post-turn changes are excluded. The candidate receives
only the approved input string and allowed fact, encoded in its normal Turn
`input` as JSON text containing `input` and `prior_context`. The candidate
MUST use its own isolated session and enforce the existing deny-effects profile.
The projected input is limited to 16 KiB, including its JSON encoding.

Absent opt-in, absent or invalid projection, and a name or value outside the
deployment allowlist all skip candidate scheduling after control success. The
projection, session ID and candidate reply are absent from comparison evidence
and XP trace attributes. Session routing and authorization stay with the
serving runtime.

## Serving and operator API

`POST /v1/turns` accepts a JSON object with a nonempty `input` string. On
control success, it returns `{"reply":"..."}` and, if scheduled,
`X-XP-Comparison-ID`. Payloads are limited to 64 KiB on the serving API and
128 KiB on the runtime API. Runtime replies are confined to the serving
adapter. Only the serving credential can invoke a turn.

`GET /v1/comparisons/{id}` requires the separate operator credential. It
returns a scoped Comparison with the immutable pipeline versions and manifest
digests, execution IDs, confirmed outcomes and runtime measurements. Pending
comparisons return HTTP 503, and unknown IDs return HTTP 404.
Once a comparison is saved, its result is immutable. Payloads, credentials
and tool arguments are excluded. Results are local operational evidence.
Operators manage retention of the private journal.

`GET /comparisons` on a deployment with a candidate serves the browser
comparison form. The page reads saved evidence through the same-origin
operator API with the bearer credential supplied for the lookup. The page
does not store the credential or include it in trace navigation. Links use
the deployment's trusted trace UI base URL and each arm's saved correlation.
Trace backend access remains subject to its own authorization.

Candidate scheduling is best effort. Work is bounded by the configured timeout
and concurrency, with no automatic redispatch. Process interruption can lose
work before a terminal result is recorded. Failed or inconsistent runtime
requests are recorded as `unconfirmed` without fabricating measurements.
