# Run an offline comparison with ThinkPixelAR

Use this adapter for model-only trials with an expected outcomes object. It
supports both the single-pair `1.0.0` and repeated `1.1.0` run versions.
Publish one runtime component per pipeline version. Its
immutable artifact represents the complete approved treatment. Each version
has a deployment binding for that artifact, the exact XP publication, the
approved ThinkPixelAG agent version, and its ThinkPixelAR runtime and profile.

1. Provision the same approved Workspace artifact in the AR deployment for
   each version. The initializer verifies one file of up to 64 KiB. Use the
   file's exact digest as the scenario's `initial_state.digest`.
2. Configure each AR deployment for a governed Run with `ToolCalls` set to zero.
   Set its `Execution.BudgetRoute` to the approved LLMGW provider ID, model ID
   and output-token limit. Qualify the pinned, native text model's context limit
   and USD pricing in LLMGW before enabling its budget profile. Verify the
   model accepts the pinned harness's Responses request, including streaming
   and any reasoning fields. Give the scoped AG caller policy permission to
   pin each approved agent version and request the scenario's budget.
3. Publish a snapshot scenario with at least one turn, a USD cap, and model
   input of up to 16 KiB. The input reaches the harness as a JSON object encoded
   as text. Have each treatment return one JSON object as its last completed
   assistant message. The evaluator compares that object with
   `expected_outcomes`. Leave `expected_state` empty for this adapter.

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
| `pipelines` | Array of approved bindings. Each entry contains `pipeline` with `pipeline_id` and `pipeline_version`, `manifest_digest` of the exact scoped registry GET body, `runtime_artifact_digest` of its single runtime component, `agent_id`, `agent_version_digest`, `runtime_spec_id`, `runtime_profile_id`, `source_reference`, `initial_state_digest`, and a `runtime` object with the AR origin `url` and `token_file`. |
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
USD nano-units round upward to whole micro-units for the XP receipt. The
adapter returns an empty final-state object and the observed outcome object.
It keeps the AR Session's Workspace isolated after compute release. A repeated
trial ID conflicts, including after process restart. Reconcile recorded AG Run
and AR Execution IDs before starting a replacement comparison.

The reference path requires AR's governed Session and Execution API,
`include=compute_release` projection, and bounded-key support in both the AR
controller and the sandbox's agentd build. It also requires LLMGW's version 1
Responses budget contract. The homelab acceptance record identifies the
dependencies exercised in each check. [Verification evidence](evidence/offline-v1.md)
