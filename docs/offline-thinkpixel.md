# Run an offline comparison with ThinkPixelAR

This adapter runs one governed turn per trial with either zero tools or one
governed tool invocation. It supports single-pair `1.0.0`, repeated `1.1.0`,
and one-call recorded replay in `1.2.0`.
Publish one runtime component per pipeline version. Its
immutable artifact represents the complete approved treatment. Each version
has a deployment binding for that artifact, the exact XP publication, the
approved ThinkPixelAG agent version, and its ThinkPixelAR runtime and profile.

1. Provision the same approved Workspace artifact in the AR deployment for
   each version. The initializer verifies one file of up to 64 KiB. Use the
   file's exact digest as the scenario's `initial_state.digest`.
2. For a model-only trial, configure AR for a governed Run with `ToolCalls` set to zero.
   Set its `Execution.BudgetRoute` to the approved LLMGW provider ID, model ID
   and output-token limit. Qualify the pinned, native text model's context limit
   and USD pricing in LLMGW before enabling its budget profile. Verify the
   model accepts the pinned harness's Responses request, including streaming
   and any reasoning fields. Give the scoped AG caller policy permission to
   pin each approved agent version and request the scenario's budget.
3. Publish a snapshot scenario with at least one turn, a USD cap, and model
   input of up to 16 KiB. The input reaches the harness as a JSON object encoded
   as text. Have each treatment return one JSON object as its last completed
   assistant message. For the exact JSON evaluator, set `expected_outcomes`
   to the expected object. Leave `expected_state` empty for a model-only trial.

Build and start the adapter from the repository root.

```sh
go build -o xp-offline-thinkpixel ./cmd/xp-offline-thinkpixel
XP_THINKPIXEL_OFFLINE_CONFIG=/etc/thinkpixel/offline-adapter.json ./xp-offline-thinkpixel
```

Supply one protected JSON configuration file. Use separately provisioned
credentials for XP registry reads, AG caller admission and cancellation, and
each AR API. The adapter caller token is the credential supplied to `xp-offline`.
Keep the adapter's bbolt journal on a private persistent volume. It retains
dispatch digests and opaque correlation IDs for reconciliation.

| Field | Value |
| --- | --- |
| `scope` | XP `organization_id`, `project_id`, and `environment_id`. |
| `caller_token_file` | File containing the scope-specific adapter bearer token. |
| `registry`, `governance` | Objects with an API origin `url` and `token_file`. |
| `pipelines` | Array of approved bindings. Each entry contains `pipeline` with `pipeline_id` and `pipeline_version`, `manifest_digest` of the exact scoped registry GET body, `runtime_artifact_digest` of its single runtime component, `agent_id`, `agent_version_digest`, `runtime_spec_id`, `runtime_profile_id`, `source_reference`, `initial_state_digest`, and a `runtime` object with the AR origin `url` and `token_file`. Set optional `tool_calls` to `1` for the one-call profile. The default is zero. For replay, also set `replay_recording_digest` to the exact recording artifact digest. |
| `listen`, `tls_cert_file`, `tls_key_file` | Adapter listener, default `127.0.0.1:8082`, and its serving certificate and key. |
| `allow_loopback_http` | Optional Boolean for literal loopback origins and listener. Defaults to false. |
| `journal_path` | Exclusive journal file owned by the adapter. |
| `poll_interval`, `request_timeout`, `cleanup_timeout` | Optional durations. Defaults are 500 ms between release reads, 30 s for registry reads and HTTP request setup, and 10 s for a cancellation request after interruption. The model Run deadline leaves time for cleanup within the trial deadline. |

Set `XP_OFFLINE_RUNTIME_URL` to the adapter's origin and
`XP_OFFLINE_RUNTIME_TOKEN_FILE` to its caller credential. Then run the
[operator quick start](offline.md#quick-start). Set `XP_OFFLINE_TRIAL_TIMEOUT`
to cover cold sandbox creation and confirmed release on the deployment.

The adapter opens a fresh Session for each trial, then requests a separate AG
Run pinned to the approved version. AR claims that Run under its worker
identity. A confirmed terminal receipt requires the starting artifact digest,
tool ceiling, gateway-measured model cost and confirmed compute release.
USD nano-units round upward to whole micro-units for the XP receipt.
The AR Session's Workspace remains isolated after compute release. A repeated
trial ID conflicts, including after process restart. Reconcile recorded AG Run
and AR Execution IDs before starting a replacement comparison.

For trace lookup XP uses the W3C context from AR's normal execution-create
response. It identifies the AR server span for that execution. Use an AR build
with OTLP export support and set `OTEL_EXPORTER_OTLP_ENDPOINT` to the trusted
collector's OTLP/HTTP base URL. Configure retention and operator access in the
trace backend. In the retained span, `thinkpixelar.execution.id` should match the
`execution_id` returned by `xp-offline trace`. The AR rc.3 executable provides
W3C trace context without export support.
[AR trace configuration](https://github.com/bdobrica/ThinkPixelAR/blob/main/docs/configuration.md#trace-export)

The reference path requires AR's governed Session and Execution API,
`include=compute_release` projection, and bounded-key support in both the AR
controller and the sandbox's agentd build. It also requires LLMGW's version 1
Responses budget contract. The homelab acceptance record identifies the
dependencies exercised in each check. [Verification evidence](evidence/offline-v1.md)

## One governed tool call

1. Use a published scenario whose tool-call cap is at least one. Set both
   pipeline bindings' `tool_calls` and the corresponding AR deployment's
   `Governed.ToolCalls` to `1`. AG must authorize the pinned agent version and
   exact tool grant. Use a first-generation Workspace with one approved file.
2. Configure the normal TG per-Run gateway with one pinned tool version and
   `run_gateway.access.bounded_tool_budget: true`. Set its applicable
   `read_call_id` or `side_effect_call_id` to `bounded-run-call-v1`. Have your
   AR credential provisioner bind each admitted Run to that gateway and
   propagate its deadline. Include `bounded-run-call-v1` in the scenario input
   as the value for the required `thinkpixel_tool_call_id` tool argument. AR
   checks the authenticated budget proof before starting the sandbox.
3. Use an AR controller and agentd that support a bounded model key with an MCP
   bearer. Configure `Execution.BudgetRoute.tool_name` and, if the client uses
   a namespace, `tool_namespace` for the exact gateway function. LLMGW must
   support Responses budget `1.1.0`. Choose a harness model profile that
   declares the function in the top-level Responses `tools` array. The budget
   profile rejects input-level `additional_tools` declarations. Set the
   scenario cost ceiling to cover the model rounds needed to use the tool and
   finish the turn.
4. Publish `expected_state` with one key, `workspace_artifact_digest`, whose
   value is the expected `sha256:` digest of the final file bytes. Have the
   harness return a final JSON object such as `{}` when the evaluation only
   checks Workspace state. Run the
   [tool-enabled quick start](offline.md#compare-a-tool-enabled-scenario).

TG allocates the one logical call before effects and still authorizes each new
invocation with AG. AR confirms the budget usage, reads the Workspace digest
after stopping the harness, and confirms compute release. XP scores the digest
and records the evaluation. The scoped AR events retain the usage and digest
for operator inspection.

Before dispatching a comparison, check that the configured TG origin supports
the one-call budget receipt. AR reads it with the exact Run bearer. The TG
`v0.1.0-rc.3` standing multi-Run endpoint returns HTTP 404 on that route. Use
the per-Run gateway configuration for this release. [TG receipt contract](https://github.com/bdobrica/ThinkPixelTG/blob/v0.1.0-rc.3/docs/contracts/mcp.md#one-call-budget-receipt)

For the ticket example, select a tool that can update the approved file inside
the Run's Workspace through the runtime's authorized interfaces. The deployed
GitHub tools operate on pull requests.

## Replay one governed tool response

1. Publish a scenario with a one-call read-only tool workflow, then retain a
   recording for that exact snapshot and scenario. Include one interaction
   with the published tool ID, tool version, arguments, and response. Use a
   secret-free response that validates against the tool's output schema.
2. Configure a TG standing gateway with `standing_gateway.replay_recording_file`
   pointing to the exact retained bytes, one pinned read-only tool, and a
   trusted control token file. Give this gateway no live tool provider
   configuration or credentials. Allow its network access to AG and storage.
3. Configure each AR profile as in [One governed tool call](#one-governed-tool-call).
   Point `Governed.TGControlEndpoint`, `Governed.TGControlTokenFile`, and
   `Execution.MCPEndpoint` at the replay gateway and its control credential.
   Include TG's CA in `Execution.ModelCAFile`. Use AR and TG builds with
   `/mcp/tool-budget/v2` support. Both XP pipeline bindings must set
   `tool_calls: 1` and the same `replay_recording_digest`.
4. Run the [replay quick start](offline.md#replay-recorded-tool-responses).
   For the one-call comparison, the covered arm must request the recorded
   arguments. The uncovered arm can request different arguments that AG also
   authorizes. Inspect `control.json` and `candidate.json` in the output directory.

AG still authorizes each Run and each new invocation. AR checks TG's open
receipt for the Run and exact recording before starting the sandbox, then
closes the slot and verifies the bound receipt. XP records
`REPLAY_DIVERGED` without a score when AR confirms divergence. The CLI
exits nonzero after retaining both evaluation envelopes. An unavailable or
inconsistent receipt leaves the trial unconfirmed.
