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

On the homelab operator host, `~/.local/state/thinkpixel-xp-phase6` contains
`refresh-admission.py` and `qualify.py`. Run them in that order from the operator
directory to refresh the isolated admission credentials and exercise the
private serving endpoint through temporary port-forwards.
