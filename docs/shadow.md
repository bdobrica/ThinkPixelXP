# Inspect a shadow turn

Use a dedicated route for approved inputs. Configure two published
pipeline versions and a separate candidate runtime with its own credential.
The candidate credential needs access only to an isolated execution profile
that denies business writes. Start with synthetic input.

## Quick start

Build the serving adapter and start it with your deployment configuration.
The [configuration reference](#configuration) lists the required settings.

```sh
go build -o xp-shadow ./cmd/xp-shadow
XP_SHADOW_CONFIG=/etc/thinkpixel/shadow.json ./xp-shadow
```

Set `SHADOW_URL` to the adapter's origin, and set `SERVE_TOKEN_FILE` and
`INSPECT_TOKEN_FILE` to the paths of its two caller credentials. Send one turn
through the normal serving endpoint. The workflow below uses `curl` and `jq`.

<!-- shadow-acceptance -->
```sh
curl -fsS -D turn.headers -o turn.json -X POST "$SHADOW_URL/v1/turns" \
  -H "Authorization: Bearer $(cat "$SERVE_TOKEN_FILE")" \
  -H 'Content-Type: application/json' \
  --data '{"input":"What is the status of the sample ticket?"}'
jq -r .reply turn.json
```

The reply comes from the control. The comparison ID is present when the
adapter has capacity to schedule the candidate. A candidate may still be
running when the reply arrives.

```sh
comparison_id=$(awk 'tolower($1) == "x-xp-comparison-id:" {gsub(/\r/, "", $2); print $2}' turn.headers)
test -n "$comparison_id"
curl -fsS --retry 30 --retry-delay 1 --max-time 5 \
  -H "Authorization: Bearer $(cat "$INSPECT_TOKEN_FILE")" \
  "$SHADOW_URL/v1/comparisons/$comparison_id" -o comparison.json
jq '{control, candidate}' comparison.json
```
<!-- /shadow-acceptance -->

With trace export enabled on the adapter and both runtimes, look up each
arm's `trace.trace_id` and `trace.span_id` in your trace backend.
The shadow span carries `execution.purpose=shadow`. Its saved result reports
`outcome`, `cost` (USD micros), and `duration_ms` measured by the runtime.
`unconfirmed` means the adapter did not receive a valid terminal receipt and
has no confirmed usage. A missing trace means the runtime supplied no valid
correlation for that turn. Use these results to inspect candidate behavior
before exposure.

## Quick start for one candidate fallback

Use the stateless setup with a candidate runtime that supports the
[1.2.0 diagnostics contract](contracts/shadow.md#candidate-diagnostics).
Set `candidate.diagnostics` to `true` in `XP_SHADOW_CONFIG`. In the isolated
runtime, approve `ticket-primary` and `ticket-backup` for the same shadow
profile. For this synthetic turn, have an external model fixture return
HTTP 503 from `ticket-primary` and a successful response from `ticket-backup`.
Keep the backup within the same deadline, budget, and deny-effects profile.
For the browser acceptance fixture, have the backup request `write-ticket`,
deny it in the candidate profile, and apply `ticket-reply-policy` to the final
reply. Set `otlp_traces_url` on `xp-shadow` and enable trace export in both
runtimes.

Reuse the three shell variables from the stateless quick start.

<!-- diagnostics-shadow-acceptance -->
```sh
curl -fsS -D turn.headers -o turn.json -X POST "$SHADOW_URL/v1/turns" \
  -H "Authorization: Bearer $(cat "$SERVE_TOKEN_FILE")" \
  -H 'Content-Type: application/json' \
  --data '{"input":"What is the status of the sample ticket?"}'
jq -r .reply turn.json
```

Expect the control's reply, `The sample ticket is open.`, while the candidate
can still be running. Use the same comparison ID to inspect all three events.

```sh
comparison_id=$(awk 'tolower($1) == "x-xp-comparison-id:" {gsub(/\r/, "", $2); print $2}' turn.headers)
test -n "$comparison_id"
curl -fsS --retry "${SHADOW_POLL_TRIES:-30}" --retry-delay "${SHADOW_POLL_DELAY:-1}" --max-time 5 \
  -H "Authorization: Bearer $(cat "$INSPECT_TOKEN_FILE")" \
  "$SHADOW_URL/v1/comparisons/$comparison_id" -o comparison.json
jq -e '.candidate | select(.outcome == "completed" and
  any(.diagnostics.events[]; .kind == "model_fallback" and
    .from_route == "ticket-primary" and .to_route == "ticket-backup" and
    .reason == "provider_unavailable")) |
  {outcome, cost, duration_ms, trace, diagnostics}' comparison.json
```
<!-- /diagnostics-shadow-acceptance -->

Open the candidate's `trace.trace_id` and `trace.span_id` in your trace
backend. The saved events show the backup route and why the runtime switched.
The browser fixture also records the denied `write-ticket` call and the
`ticket-reply-policy` decision. The cost and duration cover the entire
candidate turn.
From a source checkout, run
`go test -run '^TestDiagnosticsShadowQuickStart$' -v ./shadow/integration`
to exercise these commands with disposable runtimes and a trace receiver.

### Governed fallback setup

Use the [governed ThinkPixel serving deployment](#use-governed-thinkpixel-serving)
with a zero-tool candidate and an approved AG agent version that names
`ticket-primary` and `ticket-backup`. In a fresh governance instance, provision
the workload principal for the candidate's existing mTLS binding. Configure its AR
`Execution.BudgetRoute` with its exact primary provider and model IDs. Add
`fallback` with the backup's `provider_id`, `model_id`, and `provider_model`.
Approve both native text routes in LLMGW with qualified USD pricing.

Disable the synthetic primary provider in the disposable gateway catalog
before the turn. The gateway selects the pinned backup before any billable
primary request. Set the adapter's `pipeline_turn.fallback` to
`{"primary":"ticket-primary","backup":"ticket-backup"}`, publish the matching
runtime binding, and enable `candidate.diagnostics` in the serving profile.
Run the same two shell blocks. Expect one backup dispatch under the AG Run's
budget and a `provider_unavailable` fallback in the saved comparison. Use the
[governed tool quick start](#quick-start-for-one-governed-tool-and-guardrail-receipt)
to exercise tool and guardrail receipts.
Set `SHADOW_POLL_TRIES=48` and `SHADOW_POLL_DELAY=5` for cold sandbox starts.

## Quick start for one governed tool and guardrail receipt

Use the [governed serving deployment](#use-governed-thinkpixel-serving) in
a disposable lane. Pin one read-only tool version and allow one call in the
candidate's AG Run. Enable TG's mandatory `pre_tool_guardrail` and AR's
`Workspace.Governed.ToolDiagnostics`. Use the usual bounded tool model route.
Configure GR with one immutable `pre_tool` policy that blocks the synthetic
tool arguments. Set XP's `candidate.diagnostics` to `true`, the candidate
binding's `tool_calls` to 1, and pin the tool and policy in
`pipeline_turn.tool_diagnostics` as described in the
[diagnostics contract](contracts/shadow.md#candidate-diagnostics).

Use an external model fixture that requests the pinned read-only call and
continues after TG returns a policy block. Reuse the three shell variables
from the stateless quick start.

<!-- governed-tool-diagnostics-acceptance -->
```sh
curl -fsS -D turn.headers -o turn.json -X POST "$SHADOW_URL/v1/turns" \
  -H "Authorization: Bearer $(cat "$SERVE_TOKEN_FILE")" \
  -H 'Content-Type: application/json' \
  --data '{"input":"What is the status of the sample ticket?"}'
jq -e '.reply == "The sample ticket is open."' turn.json
```

```sh
comparison_id=$(awk 'tolower($1) == "x-xp-comparison-id:" {gsub(/\r/, "", $2); print $2}' turn.headers)
test -n "$comparison_id"
curl -fsS --retry "${SHADOW_POLL_TRIES:-48}" --retry-delay "${SHADOW_POLL_DELAY:-5}" --max-time 5 \
  -H "Authorization: Bearer $(cat "$INSPECT_TOKEN_FILE")" \
  "$SHADOW_URL/v1/comparisons/$comparison_id" -o comparison.json
jq -e '.candidate | select(.outcome == "completed" and
  .diagnostics.truncated == false and .diagnostics.events == [
    {kind:"guardrail", policy_id:"ticket-tool-policy", stage:"pre_tool", decision:"block"},
    {kind:"tool", tool_id:"read-ticket", outcome:"denied"}
  ]) | {outcome, cost, duration_ms, trace, diagnostics}' comparison.json
```
<!-- /governed-tool-diagnostics-acceptance -->

The control replies independently. In the candidate's trace, check the
`guardrail.decision` and `tool.outcome` events. The TG receipt identifies
the GR evaluation and the tool's terminal state. The provider should receive
zero tool requests for this call.

## Quick start for the browser comparison

In `XP_SHADOW_CONFIG`, set `trace_ui_url` to your operator-accessible Jaeger
base URL, for example `https://traces.example.com/jaeger`, and start
`xp-shadow`. Sign in to the trace backend separately if it requires access.
Run the [fallback quick start](#quick-start-for-one-candidate-fallback) to
get a saved comparison and its `comparison_id`, or reuse an ID you already have.

1. Open `$SHADOW_URL/comparisons` in your browser. Paste the ID into
   **Comparison ID**, paste the contents of `INSPECT_TOKEN_FILE` into
   **Operator token**, and select **Open comparison**.
2. Compare **Control** and **Candidate** side by side. For the fallback run
   both completed, and the candidate cost 25 USD micros. Both latencies are
   runtime measurements in milliseconds. Under **Candidate events**, read
   the switch to `ticket-backup`, the denied `write-ticket` call, and the
   allow decision from `ticket-reply-policy`, in that order.
3. Select **Open candidate trace**. In the new tab, check the candidate
   execution span and `execution.purpose=shadow`. The **Open control trace**
   link uses the separately recorded control trace.

Without `trace_ui_url`, the view shows the saved trace and span IDs for
manual lookup. When a measurement or correlation is missing, the view marks
it as unavailable. If the comparison is still pending, wait a moment and
submit the same ID again.

From a source checkout with Node.js, Chromium, `curl`, and `jq` installed,
run `make verify-shadow-browser`. Set `CHROMIUM` to the browser executable
if it is installed under a different name. The browser test opens the
comparison saved by the disposable fallback run above.

## Quick start for one session turn

Use a dedicated serving credential and one synthetic session. In the control
application, seed the open sample ticket with the prior fact `ticket_region=west`.
Configure its [session turn endpoint](contracts/shadow.md#session-turns) to
export that fact from the pre-turn state. Point `xp-shadow` at that control and
your usual isolated candidate. Add this to the shadow configuration and start
`xp-shadow` as above.

```json
{
  "session": {
    "id": "sample-ticket-session",
    "context_fact": "ticket_region",
    "allowed_values": ["west"]
  }
}
```

In the candidate pipeline, read the approved fact from `prior_context` and
answer the current request in `input`. Use the same three shell variables as
the stateless quick start. Ask for the region and have the control record the
review in its session.

<!-- session-shadow-acceptance -->
```sh
curl -fsS -D turn.headers -o turn.json -X POST "$SHADOW_URL/v1/turns" \
  -H "Authorization: Bearer $(cat "$SERVE_TOKEN_FILE")" \
  -H 'Content-Type: application/json' \
  --data '{"input":"What region is the sample ticket in? Record that I reviewed it.","shadow":true}'
jq -r .reply turn.json
```

Expect the control's reply, `The sample ticket is in west. Review recorded.`
The candidate can still be running when this reply arrives.

```sh
comparison_id=$(awk 'tolower($1) == "x-xp-comparison-id:" {gsub(/\r/, "", $2); print $2}' turn.headers)
test -n "$comparison_id"
curl -fsS --retry 30 --retry-delay 1 --max-time 5 \
  -H "Authorization: Bearer $(cat "$INSPECT_TOKEN_FILE")" \
  "$SHADOW_URL/v1/comparisons/$comparison_id" -o comparison.json
jq -e '.candidate.outcome == "completed" and
  (.control.trace.trace_id | type == "string") and
  (.candidate.trace.trace_id | type == "string") and
  (.control.trace.trace_id != .candidate.trace.trace_id)' comparison.json
```
<!-- /session-shadow-acceptance -->

In the control application's session view, check that only its review was
recorded. The candidate runs in a fresh session with its own trace and uses
the exported region as text input. Inspect its trace with the same operator
lookup as above. If you omit `shadow`, or the control cannot export the
approved fact, expect a normal control reply with no comparison ID.

## Quick start for one workspace write

Use two published pipelines on a dedicated synthetic ticket route. Seed the
candidate's fresh Workspace with only `status.txt`, containing `open` and a
newline. Configure the candidate pipeline to update that file in place to
`closed` followed by a newline when asked to close the sample ticket. The
serving application retains its own ticket store and authority. If your
control persists that ticket, use its normal serving integration.

Use the [governed serving setup](#use-governed-thinkpixel-serving) for the
candidate, with zero governed tools and a dedicated AR lane.

1. In the lane's Workspace config, set `ObserveWorkspace` to `true`, configure
   the immutable initializer with `Artifact.File` set to `status.txt`, and
   leave checkpoint publication disabled. Exclude the serving store from
   the candidate's mounts, credentials, and network policy.
2. Set `Execution.BudgetRoute.tool_name` to the runtime's approved client-side
   local editing function and omit `tool_namespace`. Use a model profile
   that declares that function in the top-level Responses `tools` array.
   For Codex 0.180.0, use `shell_command` for a profile that declares it or
   `exec_command` for a Unified Exec profile, including unknown model slugs
   that use the bundled fallback profile.
   [Pinned Codex model catalog](https://github.com/openai/codex/blob/rust-v0.180.0/codex-rs/models-manager/models.json)
   [Pinned Codex fallback profile](https://github.com/openai/codex/blob/rust-v0.180.0/codex-rs/models-manager/src/model_info.rs#L90-L99)
3. Set `workspace_write_file` to `status.txt` in the candidate's
   `pipeline_turn` config and the `candidate` entry in `XP_SHADOW_CONFIG`.
   Start the normal adapters and reuse the three shell variables from the
   first quick start.

<!-- workspace-shadow-acceptance -->
```sh
curl -fsS -D turn.headers -o turn.json -X POST "$SHADOW_URL/v1/turns" \
  -H "Authorization: Bearer $(cat "$SERVE_TOKEN_FILE")" \
  -H 'Content-Type: application/json' \
  --data '{"input":"Close the sample ticket."}'
jq -r .reply turn.json
```

The control replies as soon as its turn completes. Look up the candidate by
the comparison ID. The lookup allows about four minutes for cold provisioning,
execution, and compute release.

```sh
comparison_id=$(awk 'tolower($1) == "x-xp-comparison-id:" {gsub(/\r/, "", $2); print $2}' turn.headers)
test -n "$comparison_id"
curl -fsS --retry 48 --retry-delay 5 --max-time 5 \
  -H "Authorization: Bearer $(cat "$INSPECT_TOKEN_FILE")" \
  "$SHADOW_URL/v1/comparisons/$comparison_id" -o comparison.json
jq -e '.candidate | select(.outcome == "completed" and
  .workspace.file == "status.txt" and .workspace.initial_digest != .workspace.final_digest) |
  {outcome, workspace, trace}' comparison.json
```
<!-- /workspace-shadow-acceptance -->

The workspace observation gives the candidate's Session and Workspace IDs,
the file, and the digests before and after the turn. Use a scoped read-only
storage inspection in the candidate lane to open that Workspace and compare
the file with `final_digest` using `sha256sum`. In your trace backend open
`trace.trace_id` and `trace.span_id` for the candidate run. An unchanged digest
means the file ended with its original bytes. An `unconfirmed` outcome means
XP did not receive a valid terminal receipt and workspace observation.

## Use governed ThinkPixel serving

Start with one synthetic request on a dedicated stateless route. Publish two
pipeline versions, each with a single immutable runtime artifact. Bind each
version to its approved AG agent version, AR spec and profile, and the same
read-only starting artifact. Provision each arm with its own caller and
service credentials. Give the candidate a separate AR deployment, Workspace
storage without serving data, and an enforced network profile that can reach
only its required runtime services. Exclude routes and credentials that can
change serving state. Use the AR zero-tool budget profile by default. For
one scoped, read-only candidate tool, follow the
[governed tool quick start](#quick-start-for-one-governed-tool-and-guardrail-receipt).
On the homelab, provision both lanes with the [SSD CSI storage settings](#ssd-storage-on-the-homelab).

Start two instances of the normal ThinkPixel runtime adapter. In each config
reuse the [ThinkPixel binding fields](offline-thinkpixel.md), configure exactly
one live pipeline, and add `pipeline_turn` with `purpose`
(`production` for control, `shadow` for candidate), a `max_cost_micros` ceiling,
and optional `timeout` (default `2m`). Use a private journal per instance.
Set `request_timeout` and `candidate_timeout` on `xp-shadow` to cover AR startup,
execution, and compute release. Each runtime adapter also applies its own
timeout and cost ceiling.

```sh
go build -o xp-offline-thinkpixel ./cmd/xp-offline-thinkpixel
XP_THINKPIXEL_OFFLINE_CONFIG=/etc/thinkpixel/control-turn.json ./xp-offline-thinkpixel
XP_THINKPIXEL_OFFLINE_CONFIG=/etc/thinkpixel/shadow-turn.json ./xp-offline-thinkpixel
```

Run the two adapter commands in separate processes. Point `xp-shadow`'s
`control` and `candidate` at their respective origins and caller credential
files. Set `xp-shadow`'s `otlp_traces_url` and configure OTLP/HTTP export in
both runtime adapters and both AR deployments via `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`.
Then run the [quick start](#quick-start).

Each saved correlation opens the governed turn span with its `execution.purpose`
and `thinkpixelar.execution.id`. The AR execution-create span is a child in the
same trace. Duration is the interval between AR's started and terminal events,
rounded up to milliseconds. Cost comes from AR's terminal model usage. The
adapter confirms compute release before reporting a terminal result. Manage
retention of Sessions and their independent Workspaces in AR.

### SSD storage on the homelab

Use the Democratic CSI local ZFS driver on the Kata worker. The two
StorageClasses use `WaitForFirstConsumer` so their volumes follow the
scheduled sandbox on that worker.

```sh
kubectl get storageclass zfs-local xp-shadow-scratch-ssd \
  -o custom-columns=NAME:.metadata.name,DRIVER:.provisioner,BINDING:.volumeBindingMode,RECLAIM:.reclaimPolicy
kubectl get storageclass zfs-local -o jsonpath='{.metadata.uid}{"\n"}'
```

In the protected AR Workspace configuration, set `StorageClass` to
`zfs-local`, `StorageClassUID` to the returned UID, and
`StorageProvisioner` to `org.democratic-csi.local`. This class retains
the candidate Workspace and vendor state for scoped inspection.

In the approved `local-sessions.json` implementation and the listener's
`Execution.Template`, set `scratch_storage_class` to
`xp-shadow-scratch-ssd`. For a new homelab installation, create this class
with the `zfs-local` driver, ZFS filesystem parameters and binding mode,
and set its reclaim policy to `Delete`. This releases scratch storage with
the sandbox. Start each comparison in fresh Sessions and check the bound
PV's `spec.csi.driver` when qualifying the lane.

## Configuration

Supply a protected JSON file through `XP_SHADOW_CONFIG`.

| Field | Value |
| --- | --- |
| `scope` | XP `organization_id`, `project_id`, and `environment_id`. |
| `serve_token_file`, `inspect_token_file` | Distinct credentials for approved serving traffic and operator reads. Restrict the serving credential to callers authorized to copy the input to the candidate. |
| `registry` | Scoped XP registry origin `url` and read credential `token_file`. Both versions are resolved on startup. |
| `control`, `candidate` | Each has an origin `url`, a `token_file`, a `pipeline` with `pipeline_id` and `pipeline_version`, and a positive `max_cost_micros` ceiling. Omit `candidate` to serve control only. Candidate origin, credentials and pipeline version must be distinct from the control. |
| `candidate.workspace_write_file` | Optional name of the one file in the candidate's isolated Workspace. Requires a runtime configured for the same file. Uses the 1.1.0 turn contract or 1.2.0 with diagnostics enabled. |
| `candidate.diagnostics` | Opt into the 1.2.0 turn and comparison contract for runtime-reported model fallback, tool, and guardrail events. Defaults to `false`. Requires candidate runtime support. |
| `session` | Optional single-session binding for a control that implements the session turn contract. Supply `id`, one `context_fact` name, and its `allowed_values`. Scope the serving and control caller credentials to that session. |
| `journal_path` | Private bbolt file for retained results, required with a candidate. |
| `listen`, `tls_cert_file`, `tls_key_file` | HTTPS listener, default `127.0.0.1:8083`. Set `allow_loopback_http` for explicitly allowed plaintext literal loopback listeners and upstream origins. |
| `request_timeout`, `candidate_timeout`, `max_in_flight` | Control and registry timeout (default `30s`), candidate timeout (`30s`), and maximum concurrent candidate tasks (`1`). |
| `otlp_traces_url` | Optional trusted OTLP/HTTP traces endpoint. Runtimes also need export to your trace backend. |
| `trace_ui_url` | Optional browser-accessible Jaeger base URL for `/comparisons`, including its path prefix if configured. Requires HTTPS or explicitly allowed literal loopback HTTP. |

Connect services that implement the
[versioned turn contract](contracts/shadow.md). Configure candidate runtime
admission, tool and network policy, and isolated state before enabling the
candidate. The governed ThinkPixel adapter runs individual turns in fresh AR
Sessions. An application that owns a serving session supplies the stateful
control endpoint. The same governed adapter can run its isolated candidate.
