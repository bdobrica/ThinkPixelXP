# Offline comparison v1 verification

Date: 2026-12-29. Go 1.26.0, Python 3.13, and disposable PostgreSQL 16.13.

- `make verify-offline` passed. The acceptance test ran the original `1.0.0`
  operator quick start verbatim with the production
  `xp-offline` CLI. The harness published a repository-format scenario snapshot,
  two immutable pipeline versions, and the deterministic evaluator through the
  authenticated control API, then removed the separate source fixture. It supplied
  service origins, temporary credential files, and the artifact directory through
  environment variables.
- The CLI obtained one terminal result per arm through the external runtime fixture.
  The fixture checked the scope, bearer credential, starting bytes, trial limits,
  deadline, and pipeline version. The control matched expectations and the
  candidate produced a completed `false` score. The saved dispatch identities
  matched the summaries. The quick start printed both saved envelopes, which matched
  the durable ingress records byte for byte and reconciled as valid offline evidence
  with zero online analysis units.
- Ingress unavailability preserved the first envelope and stopped dispatch. An
  over-cap receipt produced a failed evaluation and stopped dispatch. A runtime
  denial left only the dispatch identity and created no execution evidence.
- `make verify` passed using the pinned Python development dependencies. It checked
  assignment vector drift, 27 Python tests, Go race tests, vet, and formatting.
- `make verify-postgres` passed with the unchanged default control-plane test
  selection. The new offline schema passed Draft 2020-12 metaschema validation.

The runtime endpoint was a disposable external fixture. Live ThinkPixelAR or
provider execution, production authorization and sandbox qualification, and broker
redelivery were outside this acceptance run. The acceptance test used the real
XP control handler, PostgreSQL registry, artifact resolver, durable ingress store,
and ledger reconciler.

## Homelab acceptance

On 2026-12-29, source revision `d594ceb` ran on ARM64 k3s in a disposable
namespace with PostgreSQL 16.13, NATS 2.14.6, and the production `xp-control`,
`xp-events`, and `xp-offline` commands. The pod services listened on loopback.
The operator ran the published quick start verbatim against externally supplied
configuration, synthetic publications, and the runtime fixture. The fixture
confirmed one request per immutable version and the same retained initial state
and caps in both requests. The control scored `true` and the candidate scored
`false`. Both CLI envelopes matched the records delivered through JetStream to
the durable XP inbox byte for byte. The disposable namespace was removed.

This run qualifies the XP publication, comparison, and evidence-delivery path
on the homelab with an external runtime fixture.

## ThinkPixel adapter acceptance

A second disposable ARM64 k3s run used the production `xp-offline-thinkpixel`
adapter alongside `xp-offline`, `xp-control`, and `xp-events`. External AG and
AR contract fixtures checked the requested agent versions, zero tool authority,
model budget, prepared Session and Run identities. Both fixture executions
reported terminal usage and required a follow-up read before compute release
was confirmed. The unmodified operator quick start produced `true` for the
control and `false` for the candidate. PostgreSQL backed the registry, and
the two locally saved envelopes matched the JetStream-delivered XP inbox
records byte for byte.

The checked adapter HTTP test also exercised persisted dispatch deduplication
after adapter reinitialization and denial of a zero-turn request. The runtime
repositories passed the gateway's PostgreSQL budget admission and concurrent
overspend test with a local upstream fixture, its migration rollback and
reapply, and AR's HTTP compute release confirmation against PostgreSQL. XP
`make verify` and `make verify-offline`, AR's Go suite and OpenAPI check, and
LLMGW `make verify-go` passed. The second disposable namespace was removed.

## Live governed homelab comparison

On 2026-12-29, the operator ran the published quick start with `support` versions
5 and 6 against the same published `support-synthetic` version 1 snapshot.
The production XP commands from `3150bdd` and AR controllers from `15e9ef0`
ran on the operator host. Disposable AG `9ad942b` and LLMGW `9f38733` services
ran on ARM64 K3s. The guest ran Codex 0.180.0 with the budget-compatible agentd
in OCI manifest `sha256:360f6398a4566e43e43a8f8a9cc7aec843fce71b4f6a2ee9ceff74c6b72ec54a`
under `kata-qemu-runtime-rs-ar331-bounded` on `k3spi-02`. An independent collector
verified both Kata Pods. The AR APIs used separate operator-only loopback credentials.

Both trial Workspaces matched the starting file retained in snapshot
`sha256:057462ea3f404d44f0b792041f215bf695e84d000d7dd18ba674c222ea7fb99e`.
AG admitted each Run under the approved agent version with zero tool calls and
a USD 0.42 spending cap. XP dispatched one model turn per trial. Both
variants used the native OpenAI Responses route `gpt-5.4-mini-2026-03-17`.
Their pinned per-request output ceilings differed.
[OpenAI model specifications](https://developers.openai.com/api/docs/models/gpt-5.4-mini)

| Arm | Output token ceiling | Reserved USD | Measured USD | XP score | XP event ID |
| --- | ---: | ---: | ---: | --- | --- |
| Control, version 5 | 128 | 0.300576 | 0.0029655 | `true` | `offline-FBNLINAACYJTS2KAXHNDU55KHZ` |
| Candidate, version 6 | 256 | 0.301152 | 0.0029655 | `true` | `offline-ZKRI3AEHTAMEWYXXCOXCCNJFEK` |

| Arm | AG Run | AR Execution | Kata Pod UID |
| --- | --- | --- | --- |
| Control | `01a2c318-d28c-7026-8fad-e31d6f15018a` | `01a2c318-d331-7b3f-926d-179b01c3bb90` | `05b36337-1125-4150-90cd-faf26ce3a229` |
| Candidate | `01a2c31a-2a85-7706-b83c-0785979efd36` | `01a2c31a-2b33-7610-91b3-ff3b758fd33e` | `452cf199-debe-44d0-8468-62192ac3ce39` |

The gateway ledger recorded one provider request per key and zero unmeasured
reservations. Both keys were disabled. AG reported `COMPLETED` for both Runs,
AR reported `SUCCEEDED` and confirmed compute release, and Kubernetes showed
both Pods and Sandboxes were gone. Both saved evaluation envelopes matched the
records delivered through JetStream to the durable XP inbox byte for byte.

A separate live gateway canary returned HTTP 402 on a second request whose
reservation would have exceeded the lifetime cap. Earlier attempts exposed a
qualification relay failure, the legacy-only credential check fixed in `15e9ef0`,
and the first model's lack of reasoning support for the pinned harness request.
XP retained unconfirmed dispatch records for the relay and credential failures.
Both model compatibility failures produced durable failed evaluation envelopes
and no provider budget reservations. The operator reconciled the interrupted
Runs, confirmed compute release and disabled every execution key.

XP `make verify` and `make verify-offline` passed. AR passed `go test ./...`
and the focused credential wire, agentd, agentd server, and LLMGW adapter tests.
The operator removed the disposable namespaces, gateway and governance state,
scratch slots, locally imported guest image references, and operator services.

## Repeated-trial acceptance

On 2026-12-29, `make verify-offline` ran the `1.1.0` operator quick start
verbatim with the production CLI, a disposable PostgreSQL registry, and an
external runtime fixture. The published count of three produced six trials
in control/candidate pairs. The fixture verified matching retained input and
starting state, independent deadlines, and caps of one turn, zero tool calls,
and 40 USD micro-units per trial. Each summary and saved envelope identified the
matching trial and execution. All six envelopes matched durable ingress
records byte for byte and reconciled with zero online analysis units.

A reused execution ID or over-cap receipt in the second pair stopped dispatch
and preserved the first pair's evidence. The `1.0.0` quick-start request still
ran one pair against a legacy adapter, which rejected `1.1.0` before execution.
Ingress failure and runtime denial retained the expected recovery files.
The ThinkPixel adapter's HTTP test confirmed a governed terminal receipt at
index one through external AG and AR fixtures. The `1.1.0` schema passed
Draft 2020-12 validation and trial index boundary checks. The `make verify`
aggregate gate also passed. The [live repeated comparison](#live-tool-enabled-repeated-comparison)
qualified two trials per arm through the governed runtime.

## Tool-enabled offline comparison

The [tool-enabled quick start](../offline.md#compare-a-tool-enabled-scenario)
ran verbatim through the production `xp-offline` command and ThinkPixel adapter.
A disposable PostgreSQL registry supplied the published snapshot, immutable
pipelines, and evaluator. External AG and AR contract fixtures opened an
independently authorized one-call Run and a fresh ticket Workspace for each
variant. Both Workspaces started open. The control changed its ticket to
resolved and the candidate changed its ticket to pending. A second attempted
write in each Run was rejected before changing the file.

The runtime fixture reported each file's observed digest and one consumed
tool call. XP scored the control `true` and the candidate `false`. Both saved
evaluation envelopes matched the records in the durable ingress outbox.
The adapter contract test also rejected a one-tool binding against a zero-call
scenario before Run admission and refused a terminal response without the
tool and Workspace observations. XP `make verify-offline` and `make verify`
passed.

The runtime changes were verified separately. ThinkPixelAR `3614bd3` passed
its Go suite and focused race tests for the Run-bound TLS receipt and combined
budgeted model and MCP credentials. ThinkPixelTG `71db4e2` passed its Go
suite, the MCP one-call admission and close checks, and disposable PostgreSQL
replay, concurrency, and governed connector tests. ThinkPixelLLMGW `b6a2131`
passed `make verify-go` and the PostgreSQL-backed Responses acceptance test
that forwarded the configured function and refused an over-budget provider
dispatch. That test used a temporary upstream fixture.

### Homelab deployment preflight

On 2026-12-30, AG `0.1.0-rc.3`, AR `v0.1.0-rc.3`, TG
`v0.1.0-rc.3`, and LLMGW `v0.1.0-rc.4` were ready on the homelab. The
deployed AR profile specified two tool calls and had no `Execution.BudgetRoute`.
Its standing TG endpoint returned HTTP 404 for `GET /mcp/tool-budget/v1`.

A disposable Pod used the same TG release image
(`sha256:4f1a4927003d6166ca92353828b768889c87c02e43b7df6eb8d2d6f1408d13db`)
with external per-Run configuration and the published read-only
`github.pull.get@1.0.1` tool. The HTTPS receipt reported an open one-call
budget. A request using an unreserved call ID returned
`authorization_denied`. The close receipt reported zero acquired slots,
and a subsequent MCP request returned HTTP 401. The probe stopped before
connector dispatch. Its Pod, configuration, and network policies were removed.

The ticket comparison still requires a one-call AR deployment and an approved
tool that can update the trial Workspace. The deployed GitHub tools operate on
pull requests. This preflight did not dispatch an XP comparison or observe a
first successful tool call, a second-call attempt after that success, or final
Workspace digests.

The local `make verify-offline` and `make verify` gates passed after the
homelab preflight.

## Live tool-enabled repeated comparison

On 2026-12-30, the production XP CLI and ThinkPixel adapter from `4f522e5`
ran a `1.1.0` comparison of `support` versions 51 and 52. The published
`review-synthetic-pull` scenario in snapshot
`sha256:5f33e29ade4af13e05a2e0de8af442f453cce5a763ff9003b60149ba6dff7c2a`
specified two trials per arm. The operator used AG `0.1.0-rc.3`, AR and TG
`v0.1.0-rc.3`, and LLMGW `v0.1.0-rc.4`. The lane used an isolated AG
instance, two scoped AR profiles, and a disposable TG gateway per Run. Codex
0.180.0 and the production agentd build from AR `1f302c9` ran in guest
manifest `sha256:b85a8fca6cf60caa012a2f51f92fe314ae44ffbfdc6fa9545491cfba78e919a8`.
All four guests ran under `kata-qemu-runtime-rs-ar331-bounded` on `k3spi-02`.

The external model fixture used a GPT-5.4 mini profile that declares the
MCP function in the top-level Responses `tools` array. The earlier profile
sent `additional_tools` in the input, which the bounded gateway rejected
before reserving model spend. The working route used the existing
`1.1.0` budget contract and forwarded only the pinned
`mcp__thinkpixeltg` function `github_pull_get__1_0_1`. The control and
candidate output ceilings were 128 and 256 tokens. The model fixture
returned the expected JSON for the control and a deliberately different
JSON field for the candidate. [Codex Responses request builder](https://github.com/openai/codex/blob/rust-v0.180.0/codex-rs/core/src/client.rs#L1316)

Each Run permitted one tool call and up to USD 0.42. Each harness received
a successful result from the reserved `github.pull.get@1.0.1` call and
`authorization_denied` for the second call's distinct ID. TG retained one
successful logical invocation per Run. The synthetic pull-request provider
received four reads total. AR observed one consumed slot and the same
initial and final Workspace digest for each read-only trial,
`sha256:3e75e78f19ee020151c83987dcc5761f1c874e7baeb90dcc548615915bac88dd`.
An independent read inside each live Kata Pod matched that digest. The
ticket-writing Workspace case above remains covered by the disposable
acceptance fixture.

| Arm and trial index | AG Run | AR Execution | XP event ID | Score |
| --- | --- | --- | --- | --- |
| Control 0 | `01a2c726-6445-7a44-9a5e-07736058462c` | `01a2c726-657a-7b7f-a829-086f24bfd30c` | `offline-NTRQYKSYQERP36V5XM5IY64F5C` | `true` |
| Candidate 0 | `01a2c727-3c20-786e-8205-ed1160a5bf0b` | `01a2c727-3cfb-7492-aaab-f5369a87d7c2` | `offline-ITIYBGNQTABYKFA62IK3QRWHLM` | `false` |
| Control 1 | `01a2c728-161e-7d4a-ad54-51db5eaf9727` | `01a2c728-16ec-778d-bf86-1250c0646284` | `offline-J5XV4BAEYAS3MSGQNAT7YQ7GKU` | `true` |
| Candidate 1 | `01a2c728-efe2-76c0-abce-8c4cfa8a03ed` | `01a2c728-f0d2-7535-ae9b-79e859aaa2a7` | `offline-QJARCC4IJD7AALTBP7YW2GBGAQ` | `false` |

AG reported `COMPLETED` and AR reported `SUCCEEDED` with confirmed compute
release for all four executions. Kubernetes showed no remaining trial Pods
or Sandboxes. LLMGW measured three requests and USD 0.000390 per trial
at the synthetic tariff, with zero unmeasured reservations and all four keys
disabled. XP matched the four saved envelopes byte for byte against its
JetStream-backed durable inbox. Both `make verify-offline` and `make verify`
passed.

The operator removed the disposable controllers, gateways, fixture endpoints,
scratch mounts, and imported guest references. The synthetic LLMGW provider
was disabled and its models deprecated with the metering records retained.
The standing AG policy remained on activation 26.

## Evaluation trace lookup and recorded replay

The `make verify-offline` gate runs the operator quick starts through the
production `xp-offline` binary with a disposable PostgreSQL registry, temporary
scoped artifacts, event ingress, and external runtime fixtures.

- The tool-enabled comparison links each retained evaluation to the distinct
  OpenTelemetry span exported by the fixture's execution-create handler. The
  acceptance check uses the saved evaluation ID and `xp-offline trace`, then
  matches the returned trace and span IDs to the runtime exporter and evidence.
- The replay comparison gives both arms independent cursors over one scoped
  recording. The control completes the sequence and scores `true`. The
  candidate changes the second call's arguments and receives no response.
  Ingress retains the `replay_diverged` evaluation with `REPLAY_DIVERGED`,
  no score, and the recording reference. A recording for a different scenario
  is rejected before dispatch, and a mismatched terminal recording digest
  stops the comparison without evaluation evidence for that execution.

The acceptance test uses a disposable OpenTelemetry exporter. The
[homelab trace check](#homelab-evaluation-to-trace-lookup) covers retained AR
spans. Governed replay through the ThinkPixel deployment remains open.

`make verify` also passed with the pinned Python development requirements.

## Homelab evaluation-to-trace lookup

On 2026-12-30, the production XP CLI from `a208279` ran against disposable
ARM64 ThinkPixelAR controllers built from `06a54f4`. The controllers exported
their normal execution-create HTTP server spans over OTLP/HTTP to Jaeger
`2.12.0`, deployed with disk-backed Badger storage and a 48-hour span TTL.
Jaeger's collector and query ports were cluster-private. The operator queried
Jaeger through a Kubernetes port-forward carried over SSH.

The comparison used the published `resolve-ticket` scenario in snapshot
`sha256:0e9e6aec1b6362cfaaaf16a56ed6f30dd268d101d791e9321e29234e1c9aa9e3`.
Each trial started from the same synthetic Workspace fixture and used one
governed model turn in its own Kata sandbox. The isolated AG instance admitted
the exact approved agent version, with zero tool calls and a USD 0.42 cap.
LLMGW enforced the separate 128- and 256-token output ceilings before
forwarding to the external synthetic model endpoint.

For each retained evaluation, the operator ran `xp-offline trace`, opened the
Jaeger span link, and matched the backend's span ID, service name and
`thinkpixelar.execution.id` attribute to the returned values.

| Arm and pipeline version | XP evaluation ID | AR Execution | Trace ID | Span ID | Score |
| --- | --- | --- | --- | --- | --- |
| Control, 9 | `scenario-MXNR7THVIXGSKLKFJDGQ7KTLCZ` | `01a2c79a-fbfd-737b-9c36-e2f45c437006` | `a2375ec0a6b91dd0404c5fc94e5a5a2e` | `94b59efc6f265780` | `true` |
| Candidate, 10 | `scenario-TQPAH2IGLGDFA5YPRDMEISG5FG` | `01a2c79c-299f-766b-8533-e9d20523c10b` | `4e4137eccad63e6bae007e456ee129bc` | `385ea7500f4d940f` | `false` |

Both Runs completed and both AR Executions succeeded with confirmed compute
release. The synthetic candidate response deliberately differed from the
expected answer. LLMGW disabled both bounded keys, and both saved envelopes
matched the JetStream-backed inbox byte for byte. The two Jaeger span pages
also loaded after a backend restart.

Earlier attempts exposed a guest credential protocol mismatch, a synthetic
model pricing and capabilities mismatch, and an unconfirmed harness stop.
The operator reconciled the interrupted Runs, republished changed treatments
as new versions, and configured automatic release with checkpointing disabled
for the final single-turn comparison. The production CLI and runtime adapter
were unchanged throughout.

The operator removed the trial Workspaces, controllers, databases, and model
fixture after the comparison. The private Jaeger service and its trace volume
remain on the homelab under `thinkpixel-xp-traces`.

`make verify-offline`, XP `make verify`, AR `go test ./...`, and the AR Go
dependency inventory check passed.

## Homelab governed recorded playback

On 2026-12-30, the production XP CLI ran one trial per arm against the published
`resolve-ticket` scenario in snapshot
`sha256:ce3441628805ec9df13536a971f0e6a4e8ca8135cf1932e6728295b4afb03426`.
The two immutable runtime treatments used the same initial Workspace and the
same recording, `sha256:f8eb7e6aba53ab094596ccd41cd2a54cc377b3410fc7fc59dd640307936fea77`.
AR `0aeabec` and TG `f11686d` ran on the homelab with external configuration
and fixtures. AG authorized one read-only `github.pull.get@1.0.1` invocation
and a USD 0.42 cap per Run. The synthetic model requested the recorded arguments
for the control and a different pull number for the candidate.

| Arm and pipeline version | AG Run | AR Execution | XP evaluation ID | XP result |
| --- | --- | --- | --- | --- |
| Control, 9 | `01a2c7ba-9d53-79dd-971f-fb868552edd8` | `01a2c7ba-9e1e-78f0-af87-790e04e050ea` | `scenario-QF4A3CDTKUQWTA5STAT7ACPTD3` | `completed`, score `true` |
| Candidate, 10 | `01a2c7bb-6580-792a-8c50-8ff0167d927f` | `01a2c7bb-6664-79f5-aae0-a0c14a267804` | `scenario-7E2MMJYK3YDART47WSFKRDW26P` | `replay_diverged`, `REPLAY_DIVERGED`, score absent |

The control received the recorded response and passed the published Workspace
and outcome checks. The candidate received no recorded payload. The CLI
returned exit status 1 after both evaluation envelopes reached durable ingress.
Both envelopes matched the JetStream-backed inbox byte for byte. AR confirmed
compute release for both executions.

TG recorded one AG-authorized invocation for each Run. The control had the
recorded result and the candidate had no result. Neither invocation had a
live connector, credential, or downstream result reference. The deployed TG
had no live provider configuration or credential mounts and its only allowed
egress was to AG, its database, and DNS. Both sandbox namespaces were empty
after compute release.

XP `make verify-offline` and `make verify` passed. AR and TG passed
`go test ./...`. The AR OpenAPI check and the focused TG race checks passed.

The disposable deployments, databases, and sandbox namespaces were removed.
LLMGW retired the synthetic model and disabled its provider.

## Final-state field evaluator acceptance

`make verify-offline` runs the [field-check quick start](../offline.md#check-one-final-state-field)
through the production `xp-offline` binary with a disposable PostgreSQL registry,
scoped artifacts, event ingress, and an external runtime fixture. Both arms
return an extra `attempts` field. The control returns a resolved ticket and
scores `true`. The candidate returns a pending ticket and scores `false`.
Both saved envelopes pin published `state-check` version 2 and match the
durable ingress records byte for byte. Running the same scenario with
`state-check` version 1 scores both arms `false` under exact comparison.

## Final-state schema evaluator acceptance

`make verify-offline` publishes the schema from the
[JSON Schema quick start](../offline.md#validate-final-state-against-a-json-schema)
and runs its shell example verbatim through the production `xp-offline` binary.
A disposable PostgreSQL registry, scoped artifacts, event ingress, and an
external runtime fixture supply the environment. The control completes with a
string `ticket_status` and scores `true`. The candidate completes with a numeric
`ticket_status` and scores `false`. Both saved evaluations pin `state-check`
version 3 and match the durable ingress records byte for byte. A version
referencing an external schema file fails before dispatch.

## Tool-call count evaluator acceptance

`make verify-offline` publishes `state-check` version 4 with the exact-count
configuration from the [tool-call quick start](../offline.md#assert-exactly-one-tool-call).
It runs the shell example verbatim through the production `xp-offline` CLI and
the ThinkPixel adapter with disposable AG and AR fixtures, a PostgreSQL
registry, scoped artifacts, and event ingress. Both arms complete within the
same one-call cap. The control writes the ticket once and scores `true`. The
candidate leaves the initial Workspace intact, reports zero calls, and scores
`false`. Both saved evaluations pin `state-check` version 4 and match durable
ingress byte for byte.

## Trial cost evaluator acceptance

`make verify-offline` publishes `state-check` version 5 with the
[cost quick start](../offline.md#assert-a-maximum-trial-cost) configuration
and runs its shell example verbatim through the production `xp-offline` CLI.
A disposable PostgreSQL registry, scoped artifacts, event ingress, and an
external runtime fixture supply the environment. The fixture verifies the
40 USD micros cap in both trial requests. The control reports 10 USD micros
and scores `true`. The candidate reports 25 USD micros and scores `false`
against the evaluator's 20 USD micros threshold. Both evaluations complete,
pin published `state-check` version 5, and match the durable ingress records
byte for byte.

## Trial latency evaluator acceptance

`make verify-offline` publishes `state-check` version 6 with the
[500 ms quick start](../offline.md#assert-a-maximum-trial-duration) configuration
and runs its shell example verbatim through the production `xp-offline` CLI.
A disposable PostgreSQL registry, scoped artifacts, event ingress, and an
external runtime fixture supply the environment. The fixture returns `1.3.0`
receipts reporting 400 ms for control and 650 ms for candidate. Both trials
complete, with scores of `true` and `false` respectively. Both saved evaluations
pin `state-check` version 6 and match durable ingress byte for byte. The check
also verifies that the latency evaluator rejects a legacy run before dispatch
and that a missing duration leaves the trial unconfirmed with only its trial
intent on disk.

## Retained trajectory summary acceptance

`make verify-offline` runs the [trajectory quick start](../offline.md#retrieve-retained-trajectory-summaries)
verbatim through the production CLI with disposable RustFS, a PostgreSQL
registry, XP event ingress, and an external timed runtime fixture. Each arm's
saved evaluation contains one SHA-256 summary reference and matches its durable
ingress record byte for byte. After the run exits, two fresh CLI invocations use
those evaluations to retrieve the exact stored bytes. The summaries identify
their own evaluations and report 400 ms for control and 650 ms for candidate,
with only the allowlisted metadata despite extra fixture state and outcome fields.
Lookup rejects a summary from the other arm and an evaluation from another
scope. S3 write refusal stops the comparison after the first execution, leaving
its trial intent and no evaluation in ingress.
