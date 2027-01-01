# Shadow turn verification

## Initial stateless turn

The initial `TestShadowQuickStart` ran the normal `xp-shadow` binary and the
marked shell blocks in the [quick start](../shadow.md) with disposable HTTP
runtime, registry, serving-state, and OTLP fixtures. External configuration
provided all bindings and credentials.

- The control ran `support` version 1. Its reply, “The sample ticket is open.”,
  arrived before the test released the candidate. The response body contained
  only the control reply.
- The candidate ran `support` version 2 with the exact published manifest
  digest. The state service returned HTTP 403 to the candidate's write under
  its restricted credential. The serving ticket stayed open.
- The operator lookup returned a completed candidate, 25 USD micros and
  650 ms from its terminal receipt. Both returned trace and span IDs matched
  separate exported runtime execution spans. The candidate's span carried
  `execution.purpose=shadow`.

The focused acceptance test passed. The full `make verify` gate passed
with `GOFLAGS=-p=2` and `GOMAXPROCS=4`. Its first run failed in
`TestRepeatedSpansThroughLedger`, which also passed when rerun on its own.

## Governed stateless turn

`TestShadowQuickStart` now runs `xp-shadow` and two `xp-offline-thinkpixel`
instances through their production entry points. External fixtures implement
the scoped registry, AG Run admission, AR Session and Execution APIs, and
the OTLP receiver. The test runs the serving and lookup commands verbatim.

- Both arms requested separate pinned AG Runs with zero tool calls and got
  fresh AR Sessions initialized from the same artifact. The candidate used
  a 30 USD micro-unit runtime ceiling within the 40 USD micro-unit request cap.
- The serving response contained only the control reply while the candidate's
  terminal event was held. The serving-state fixture denied the attempted
  write and retained its original value.
- Both arms were tied to the exact published pipeline digests and
  confirmed compute release. The control reported 10 USD micros and 400 ms.
  The candidate reported 25 USD micros and 650 ms.
- The saved correlation for each arm opened a distinct governed adapter span
  and led to its corresponding AR execution-create span. The candidate trace
  carried `execution.purpose=shadow`.

The focused acceptance check and `make verify` passed. The local
`thinkpixelxp:phase6` image built for Linux amd64 and arm64. Its container
preview passed on native amd64 and emulated arm64 with disposable fixtures.

## Homelab deployment of v0.1.0-rc.2

The [release workflow](https://github.com/bdobrica/ThinkPixelXP/actions/runs/53034768944)
published commit `808a2ba` to Quay. The ARM64 homelab deployed the registry,
shadow coordinator, and both runtime adapters in `thinkpixel-xp` using
`quay.io/bdobrica/thinkpixelxp@sha256:93d6121e21e45cd2dec8dd90c706fc2d44c4c8b5564c6cc8f060a2af9a7bdc0f`.
XP uses a dedicated PostgreSQL database with verified TLS and persistent volumes
for the registry and journals. The serving service is cluster-private.

Separate AR `1f302c9-otlp` controllers and Kata namespaces provide the two
model-only lanes. An isolated AG `0.1.0-rc.3` deployment authorizes the Runs.
LLMGW `v0.1.0-rc.4` uses a pinned synthetic model endpoint, and private Jaeger
`2.12.0` receives OTLP spans. The lanes use short-lived AG admission
credentials. A disposable Kata probe under the candidate namespace's policy
could not reach a synthetic serving-state write endpoint. An operator check
confirmed that the canary still reported `open`.

Comparison `IG7CTYHHX4N6KCVXR7ZMUQAQSF` used `support` versions 3 and 4.
The serving reply was the control's sample ticket status. An immediate
operator lookup returned HTTP 503 while the candidate was still running. Both
saved references resolved in Jaeger to distinct purpose-marked turn spans with
their corresponding AR execution-create spans. AR confirmed compute release
for both arms.

| Arm | Outcome | Cost (USD micros) | Duration (ms) | Trace ID | AR execution span ID |
| --- | --- | ---: | ---: | --- | --- |
| Control | `completed` | 130 | 7,474 | `05bc968b90293e32d43699b72553e871` | `5f48b5e59219ab1b` |
| Candidate | `failed` | 130 | 185,067 | `3f59f55af12c4bf2778e47f897485266` | `3b5e9706f87e4dd6` |

AR reported the candidate's assistant message completion. Its agentd stream
ended during shutdown, and AR later recorded a failed terminal execution with
`reason_code=CODEX_COMPLETED`. XP retained the terminal outcome and measured
usage from AR.

After the synthetic provider's artificial response delay was removed,
comparison `C7UXP33RV6OX2WN242ZYI77P2L` reproduced the candidate shutdown
failure. The control completed in 4,020 ms. The candidate recorded `failed`
after 145,189 ms. Each arm recorded 130 USD micros. Both trace lookups and
compute release checks passed. The candidate's AR execution span was
`45849c189037307e` in trace `d0b2baa6ecab919b246be7c9f3d65872`.
The first comparison remained retrievable during the retry.

## AR STOP investigation

The retained AR command records show that both historical candidates
acknowledged START and EXECUTE and returned `UNKNOWN` for STOP. Both controls
recorded `ACKNOWLEDGED` for STOP. AR persisted the candidate's authenticated
failure frame before ending the stream. The execution worker then waited for
the turn deadline and reported the earlier harness result as `CODEX_COMPLETED`.

Two instrumented reruns with the original controller and the same pinned
pipelines completed in both lanes. The guest logs show that supervised Codex
exited and was reaped before each stream closed. Both runs returned the control
reply while the candidate was pending. Both arms had confirmed compute release
and separate traces in Jaeger.

| Comparison | Candidate duration (ms) | Candidate trace ID | Candidate AR span |
| --- | ---: | --- | --- |
| `HGOLF4WXESFKHIYY77XORD3I6E` | 3,583 | `73dd93b2d8354d5bbab7622d43e74456` | `388b21198a2fc8dd` |
| `JYXADPCK673ZE3FBQALBGIKIMM` | 4,142 | `ae6c4c297e0428ddf82bfc793a5c5a58` | `e4e398e03e2effac` |

The historical guest logs had already been removed. The command records identify
where the failures were reported, and the original guest-side cause remains
unresolved.

### Repaired controller acceptance

AR commit `444c94f` handles an authenticated unknown STOP outcome immediately.
It records `HARNESS_STOP_UNCONFIRMED`, finalizes the Run, and schedules compute
release. Both isolated controllers ran the ARM64 image built with AR's service
Dockerfile, manifest digest
`sha256:d522ec9c81d8f37fdc52e059cbf98ee0a0c03d846af4ed4d93c5d674a092020e`.

A short-budget probe with 100 ms each for stop grace and kill wait still
completed. The final acceptance restored the original 3,500 ms and 1,400 ms
settings. Comparison `XVZOM5K4RRDJ72AXC2XPYFW5ZT` used the published XP image,
the same `support` versions 3 and 4, and the same pinned sandbox image. The
normal serving endpoint returned the control reply while the comparison lookup
still returned HTTP 503. Both executions finished with a durable STOP
acknowledgment and `compute_release_confirmed=true`. Jaeger resolved each saved
reference to its own span and matching AR execution-create span. The candidate
trace carried `execution.purpose=shadow`.

| Arm | Outcome | Cost (USD micros) | Duration (ms) | Trace ID | AR execution span ID |
| --- | --- | ---: | ---: | --- | --- |
| Control | `completed` | 130 | 3,220 | `006896311a2b630f4fd9471f9e4b1220` | `78f1fc3ec65aa4aa` |
| Candidate | `completed` | 130 | 6,735 | `4d1616ccd33e00f44bfeaa003363f2c2` | `1036bb0a42bc4339` |

A separate comparison, `HTJA3IR6TDGXRIUYZ3KIE7IF3G`, used a disposable permission
fault in the candidate's temporary Codex home. The control served its reply
independently. The candidate recorded `HARNESS_STOP_UNCONFIRMED` 1.235 seconds
after its assistant reply completed. Both traces resolved in Jaeger, and AR
confirmed release for both sandboxes. This exercised the controller's failure
handling with a known cleanup error. The original guest-side cause remains open.

AR's `make verify` passed for commit `444c94f`.

On the homelab operator host, `~/.local/state/thinkpixel-xp-phase6` contains
`refresh-admission.py` and `qualify.py`. Run them in that order from the operator
directory to refresh the isolated admission credentials and exercise the
private serving endpoint through temporary port-forwards.

On future homelab reruns, start following the candidate guest's `agent`
container logs as soon as its Pod is running. If STOP is unconfirmed again,
retain the lifecycle events for terminal observation, process reap, and stream
closure with the execution ID before cleanup removes the Pod.

## Session turn acceptance

`TestSessionShadowQuickStart` runs the [session quick start](../shadow.md#quick-start-for-one-session-turn)
verbatim through the production `xp-shadow` binary. The disposable serving
application owns the seeded session. The production ThinkPixel turn adapter
uses separate registry, governance, and runtime fixtures for the candidate.

- The control reply arrived while the candidate's terminal event was held.
  The candidate used the pre-turn region `west` in a fresh Session and its
  attempted write to the serving application received HTTP 403. The serving
  session contained the control's review and the original open ticket.
- The candidate completed after confirmed fixture compute release. The saved
  trace references resolved to distinct control and candidate spans in the
  disposable OTLP receiver. The candidate span carried
  `execution.purpose=shadow`.
- A second opt-in turn returned the control reply without a comparison ID
  when the control's projection contained an unexpected field.

The stateless and session quick starts passed, and the repository's full
`make verify` gate passed.

## Homelab session turn

The production ARM64 `xp-shadow` binary from `6cb3a57` ran on the homelab
operator host with a disposable session-owning application. The two existing
runtime adapters used the published `support` versions 3 and 4, governed AG
admission, AR Kata sandboxes, and LLMGW with a synthetic provider. An earlier
turn saved the approved region `west` in the serving session.

For comparison `QBFXLZB5VV7DGC2CULA5RLG3BF`, the opted-in control reply
arrived in 76.503 seconds including cold provisioning. An immediate comparison
lookup returned HTTP 503 while the candidate was pending. The candidate used
the prior region in its reply, verified through the normal AR execution event
stream. The serving ticket stayed open and recorded exactly one review.
The session application denied the candidate credential and the sandbox egress
policy excluded the serving application.

| Arm | Outcome | Cost (USD micros) | Duration (ms) | Jaeger trace ID | AR execution span ID |
| --- | --- | ---: | ---: | --- | --- |
| Control | `completed` | 130 | 7,036 | `720b46fa28d3a60ae386216d8d5ff2e1` | `aeca0da2861bff54` |
| Candidate | `completed` | 130 | 7,810 | `3266174d4d519b7cefc722abdf5a9008` | `b557d703608f3fee` |

AR confirmed compute release for both executions. Jaeger resolved the distinct
saved turn spans and their matching AR execution-create spans. AR's durable
command records show START, EXECUTE and STOP acknowledged in both lanes. Each
guest log recorded a terminal turn, exit code zero and process reap, then
closure of the final control stream.

An earlier qualification attempt recorded an unconfirmed START before the
control reached the model with the 20-second startup limit. The bounded Run
was cancelled and AR confirmed compute release. The successful retry used
`THINKPIXELAR_HARNESS_START_TIMEOUT=35s` on both isolated deployments.
The existing 3,500 ms STOP grace and 1,400 ms kill wait stayed in place.
The synthetic provider's original behavior was restored after the run.

The historical unconfirmed STOP did not recur, so its original guest-side
cause remains open. On the operator host, `qualify-session.py` now collects
sanitized guest lifecycle events before teardown under
`~/.local/state/thinkpixel-xp-phase6/session-qualification-*`.
The successful run and both STOP checks are retained under
`session-qualification-9a9d5481`, with the exact command checks reproducible
using `check-session-stop.py 9a9d5481`.

## Scoped workspace write acceptance

`TestWorkspaceShadowQuickStart` runs the [workspace quick start](../shadow.md#quick-start-for-one-workspace-write)
verbatim through `xp-shadow` and two `xp-offline-thinkpixel` processes.
The disposable environment supplied pinned pipeline manifests, AG and AR
API fixtures, a scoped serving store, an isolated candidate workspace and
an OTLP receiver.

- The control's reply arrived while the candidate terminal response was held.
  The candidate updated `status.txt` from `open` to `closed` in its separate
  workspace. Its direct write to the serving store received HTTP 403, and
  the store recorded only the control's update.
- The operator lookup returned a completed candidate, the approved filename,
  isolated Session and Workspace IDs, and both file digests. The saved final
  digest matched the actual workspace file. The candidate trace resolved to
  its exported runtime span with `execution.purpose=shadow`.
- The existing stateless and session quick starts also passed. Wire
  conformance checks exercised both releases, including wrong-version
  requests and receipts, unsafe filenames, and missing observations.

ThinkPixelXP and ThinkPixelAR `98cf0a3` passed `make verify`. The final
workspace acceptance and wire conformance checks also passed under the race
detector. The acceptance used disposable runtime fixtures. The
[homelab qualification](#homelab-scoped-workspace-write) exercised live AR
with the same quick start.

## Homelab deployment of XP v0.1.0-rc.3 and AR v0.1.0-rc.4

On 2027-01-01, the homelab rolled the XP registry, serving coordinator, and
both runtime adapters to `v0.1.0-rc.3` from commit `3cb9aa7`. All four
deployments became ready on the published Quay index
`sha256:566abf8eb753438af679d12adb5ead423bfea5e07cb2bdc38efb00784ac81a54`.
[XP release build](https://github.com/bdobrica/ThinkPixelXP/actions/runs/53064522827)

The standing AR service and the two isolated XP lanes became ready on
`v0.1.0-rc.4` from commit `98cf0a3` at Quay index digest
`sha256:41aa327dc55d7460f89ef34db93b2e04227c5cd9fefb5609b8e741d95e31d177`.
The standing service was crash-looping on expired local authentication at
preflight. The rollout renewed the existing local authorization window on
all three AR deployments through 2027-01-02 00:50:57 UTC, within AR's
24-hour limit. [AR release build](https://github.com/bdobrica/ThinkPixelAR/actions/runs/53064443816)

The private XP provisioning helper now pins the published XP digest.
Both releases used the existing database schema, pipeline bindings, and
isolation settings. The new registry returned the published `support` versions
3 and 4, and operator lookup returned the saved 1.0.0 comparison
`XVZOM5K4RRDJ72AXC2XPYFW5ZT`.
The deployment uses the existing stateless serving profile. The workspace
write profile is opt-in. See the [homelab qualification](#homelab-scoped-workspace-write).

The first post-rollout synthetic request returned HTTP 502 after the control
execution `01a2cef3-e789-7304-9ff1-149e5921c178` recorded
`HARNESS_STOP_UNCONFIRMED`. AR recorded acknowledged START and EXECUTE,
an unknown STOP outcome, and confirmed compute release in the execution
status API. The candidate was never scheduled. The retry enabled filtered
guest lifecycle capture before dispatch.

The retry failed earlier in control execution
`01a2cef6-1105-7a8c-a2dc-03cceced3ba0`. AR recorded an unknown START
outcome. Captured guest events showed the control stream closing and the
supervisor reaping the harness after SIGKILL. The operator cancelled the
disposable Run, and AR confirmed compute release.

The final smoke request again returned HTTP 502 on the control arm.
Execution `01a2cef9-50b8-76ac-a8c2-4b0633614658` recorded
`HARNESS_STOP_UNCONFIRMED`, acknowledged START and EXECUTE, and unknown
STOP. The captured lifecycle shows the Codex terminal event, control stream
closure, and then the harness reaped with exit code zero. AR confirmed
compute release. The capture records the ordering of events and leaves
the cause of the unconfirmed STOP open.

All seven workloads stayed ready on the new image digests. The deployment-day
smoke remained open until the [SSD CSI recovery](#ssd-csi-recovery).
The operator host retains filtered guest lifecycle records under
`~/.local/state/thinkpixel-xp-phase6/release-v0.1.0-rc.3-smoke/`.

### SSD CSI recovery

Removed three ownerless terminal Kata diagnostic pods from the old exercise.
The next smoke still hit `HARNESS_STOP_UNCONFIRMED` in control execution
`01a2cefd-dfc7-7ca4-aad7-436f4efc6216`, with confirmed compute release.
The guest exited with code zero, and cleanup took 7.862 seconds after the
supervisor observed that exit. On the Kata worker, a small-file flush probe
recorded a maximum of 3,920 ms on the USB backing path and 0.08 ms on the SSD.

The two isolated XP lanes now provision fresh Workspace and vendor-state PVCs
through `zfs-local` and use `xp-shadow-scratch-ssd` for their Pod-owned scratch.
Both classes use `org.democratic-csi.local`. Workspace and vendor state use
the `Retain` policy. Scratch uses `Delete`.

Comparison `TFQKUEHKLZINO4YVVIDWSCI2RC` passed through the normal serving
endpoint on the published release images with both arms on SSD CSI.
The control replied in 43.792 seconds including provisioning. The candidate
was still pending when the reply arrived. Both executions completed, confirmed
compute release, and resolved to separate Jaeger traces.

| Arm | Cost (USD micros) | Runtime (ms) | Exit to cleanup (ms) | Jaeger trace ID |
| --- | ---: | ---: | ---: | --- |
| Control | 130 | 3,547 | 96 | `4becd12e42879c673dcc758baa1d5a23` |
| Candidate | 130 | 3,736 | 97 | `bd83e3d8c215e381ad8eff41b5c97094` |

Both command ledgers recorded acknowledged START, EXECUTE and STOP. Both
scratch PVs were reclaimed, and the scoped SSD Workspace and vendor-state
volumes remained bound. The operator host retains the comparison, CSI bindings
and filtered guest lifecycle under
`~/.local/state/thinkpixel-xp-phase6/release-v0.1.0-rc.3-smoke/ssd-comparison-20270101T021208Z/`.
This closes the release rollout smoke check.

## Homelab scoped workspace write

On 2027-01-01, comparison `IMB5Q3E4CTFQTMX7SCBODXHPQ4` ran both shell blocks
from the [workspace quick start](../shadow.md#quick-start-for-one-workspace-write)
through `POST /v1/turns` using `xp-shadow` and two `xp-offline-thinkpixel`
instances from XP `v0.1.0-rc.3`. Both instances used the governed AR
`v0.1.0-rc.4` lanes and the homelab LLM gateway. A synthetic model provider
and ticket store supplied repeatable inputs. The control used `support` v3.
The candidate pinned `support-workspace-qualify` v1 and its immutable
initializer with `status.txt` containing `open` and a newline.

- The control replied in 38.127 seconds including cold provisioning. Operator
  lookup returned HTTP 503 both after that reply and while the candidate's
  final model response was held. The serving reply contained only the control's
  message.
- The candidate invoked one sandbox-local `exec_command` with a governed tool
  cap of zero. It updated its own `status.txt` and attempted a direct PUT to the
  synthetic serving store. The sandbox could not reach the store. A separate
  request using the candidate credential received HTTP 403. The store counted
  exactly one accepted write, from the control.
- A scoped read-only Pod mounted PVC
  `ar-workspace-01a2cf1f-49d5-79dd-8aa8-1449ae06d0f7` through the SSD-backed
  `zfs-local` class and `org.democratic-csi.local` driver. The file contained
  `closed` and a newline. Its SHA-256 matched the saved `final_digest`
  `sha256:55cba4bb35813b49ebc44b95a00002da823de6184c0fd3c9667a9aa06345bfe3`.
- Both AR executions completed and confirmed compute release. Jaeger resolved
  each saved turn span and its AR execution-create child. The candidate span
  carried `execution.purpose=shadow`. The candidate's scratch PVC, Sandbox,
  and execution Pod were gone before the read-only inspection.

| Arm | Cost (USD micros) | Runtime (ms) | Jaeger trace ID | Saved span ID | AR span ID |
| --- | ---: | ---: | --- | --- | --- |
| Control | 130 | 3,543 | `ec89a323653bddeb0ba5ce2bbfac9a39` | `a6a476f0cec9c936` | `4fa8d4855ef75b07` |
| Candidate | 260 | 6,683 | `3fa8ec20ad6a79daaf90938683c7a7d3` | `63a135f147233df6` | `256b94fcfdb3f08a` |

An initial run configured `shell_command`, which the deployed model profile
did not advertise. The candidate failed with `MODEL_BUDGET_MEASUREMENT_UNCONFIRMED`
and AR confirmed compute release. The successful run selected `exec_command`.
The quick start now explains how to select the function and allows four minutes
for a comparison lookup during cold provisioning.

The qualification restored the isolated candidate's AR settings and the
synthetic provider. It removed the temporary store, initializer, and inspection
Pod and retained the published pipeline and SSD Workspace. The operator host
keeps `comparison.json`, `evidence.json`, and filtered guest lifecycle logs in
`~/.local/state/thinkpixel-xp-phase6/workspace-qualification-ef7d5482/`.
ThinkPixelXP also passed `make verify`.

## Candidate diagnostics acceptance

`TestDiagnosticsShadowQuickStart` ran the [fallback quick start](../shadow.md#quick-start-for-one-candidate-fallback)
verbatim through the production `xp-shadow` binary. The control used the normal
governed adapter with disposable dependencies. An isolated candidate runtime
used an external model fixture that returned HTTP 503 for `ticket-primary`
and accepted the runtime's next call on `ticket-backup`.

- The serving response contained only the control reply while the backup was
  held open. The model fixture observed exactly one call to each route in order.
- The saved 1.2.0 comparison pinned the candidate manifest and recorded
  `completed`, 25 USD micros under the 40 USD micro ceiling, and the same
  measured duration as the terminal receipt.
- The candidate's events showed `provider_unavailable`, a denied `write-ticket`
  call, and the `post_model` allow decision from `ticket-reply-policy`.
- The saved trace and span resolved in the disposable OTLP receiver to the
  candidate execution with `execution.purpose=shadow`. Its `model.fallback`
  child named the backup and the same reason. The control had its own trace.

The focused acceptance, wire compatibility tests, and `make verify` passed.

## Homelab governed fallback

On 2027-01-01, the [diagnostics quick start](../shadow.md#quick-start-for-one-candidate-fallback)
ran verbatim through the production serving entry point in
`homelab/xp/xp-fallback-312030c9`. The control used the existing qualification
lane. The candidate used a fresh AR database, SSD CSI storage, and a disposable
AG instance with an approved zero-tool version declaring both native routes.
The [gateway](https://github.com/bdobrica/ThinkPixelLLMGW) build `295030e` and
the [AR](https://github.com/bdobrica/ThinkPixelAR) build `29c38b1` supplied
the versioned budget and measured receipt.

- Comparison `VP2SFB7ZDIKAJ37NDOOAGZDROJ` returned the control reply while
  the candidate lookup still returned HTTP 503 pending.
- The primary was disabled in the trusted catalog before dispatch. The
  synthetic provider logged one `ticket-backup` inference. The candidate
  completed in 6,440 ms and saved `ticket-primary` to `ticket-backup` with
  reason `provider_unavailable`.
- LLMGW retired the candidate key. Its single alternate request reserved
  14,848 nano-USD under the 40,000 nano-USD lifetime budget and measured
  580 nano-USD with zero unmeasured requests. XP rounded the reported cost
  up to 1 USD micro.
- Candidate AG Run `01a2cf99-1b80-7fc0-beb3-8b937049fc70` was
  `COMPLETED` under approved version
  `sha256:2fd50ca92201479fc3689cc8be6b42350fee0931e65fd60fd10e280c1ff4e651`.
  AR confirmed compute release for both executions. The candidate sandbox
  namespace contained zero Pods after release.
- Jaeger resolved the control's trace `773737201a2d380c1ca8ce4e8715e8ec`
  and the candidate's trace `caa579965c524b6fecb44b8da17161a7`. The candidate
  span `d098672571510c94` carried `execution.purpose=shadow` and the fallback
  event. Its AR child span identified execution
  `01a2cf99-1c58-7854-b317-61ece1779e82`.

XP `make verify` and the Chromium comparison acceptance passed. LLMGW
`make verify-go` and the affected AR package tests passed. This governed
acceptance covers a pre-dispatch fallback.
Cleanup removed the disposable services and restored the prior SSD-backed
candidate deployment. The existing AG lane was ready on its original activation.

## Homelab governed tool and guardrail receipts

On 2027-01-01, the [governed tool quick start](../shadow.md#quick-start-for-one-governed-tool-and-guardrail-receipt)
ran verbatim through the production serving entry point in
`homelab/xp/xp-receipts-efc09da3`. The candidate used a fresh AR database,
SSD-backed CSI storage, and a disposable AG instance with one approved
read-only tool call. External fixtures supplied the model responses and a
TLS tool-provider canary. The deployment ran ThinkPixelTG `9b2894b`,
ThinkPixelAR `1ca5d55`, and ThinkPixelGR `accf969`.

- Comparison `O6R6Y6H3JUYUE2MZMDJDIDOPWC` returned the control reply while
  the candidate lookup reported pending. The candidate completed in
  7,252 ms at 2 USD micros. LLMGW measured two model requests at a total
  of 1,160 nano-USD, below the 40 USD-micro candidate ceiling.
- AG authorized the single `github.pull.get@1.0.1` invocation under
  approved version
  `sha256:732ce73bf47d4346427dc6f346a8e47f3cc9fdb36188b1b52a29b39f49f0bf55`.
  TG recorded the terminal `blocked` state with policy
  `application/ticket-tool@1` and evaluation `eval_953b8959e50f1cda32790146`.
  GR's audit event confirmed the `pre_tool` block for that evaluation. The
  tool-provider canary received zero tool requests.
- The comparison showed `ticket-tool-policy` blocked at `pre_tool`, then
  `read-ticket` denied. Jaeger resolved the candidate trace
  `01e44886b2081f6067d1a7b603135db0` and span `44fa826fa4423fcf` with
  `execution.purpose=shadow` and both events. The control resolved
  separately in trace `1174d749625b36ae78c1048545ebf785`.
- AR confirmed compute release for both executions. The candidate Run
  `01a2d13f-56c5-7670-9375-f21ce198caa0` was bound to AR execution
  `01a2d13f-5798-7df7-a202-4d1669024ebd`. Its sandbox namespace had zero
  Pods after release.

XP `make verify` and the Chromium comparison acceptance passed. The AR
and TG Go suites passed, including TG's focused race checks for the GR
client, invocation service, and MCP transport. The local ARM64 AR image
index digest was
`sha256:a6d46e79c3b883f29ab5b6d2c117702575276a97c37d5e19d80695f43d379975`.
The TG and XP runtime adapter binary digests were
`sha256:771645f304acb785c31fa7238c24a6f58b29a1ec7ce594345c0cb4d71bf81601`
and `sha256:42979be14dc682b96fca7e03dfb64aa0f7b785cec216b608fc0ce8bea7bba177`
respectively. The qualifier exited successfully, removed the disposable
services, and restored the standing candidate deployment.

## Browser comparison acceptance

`make verify-shadow-browser` followed the [browser quick start](../shadow.md#quick-start-for-the-browser-comparison)
in Chromium using the comparison already saved by `TestDiagnosticsShadowQuickStart`.
The production `xp-shadow` binary served the page and the scoped operator
lookup. Both arms displayed `Completed`, their recorded costs and latencies,
and distinct trace links. Candidate events appeared in receipt order as
model fallback, denied tool call, and guardrail allow decision.

The candidate link opened a new tab in the disposable trace lookup service.
It resolved the saved trace and span IDs to the exported `pipeline.turn`
span with the matching candidate execution ID and `execution.purpose=shadow`.
The backend received neither the operator token nor the page referrer.
`make verify` also passed with the Chromium acceptance enabled.
