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
Qualification with deployed AG and AR, the homelab's runtime isolation, and
its retained trace backend remains open.
