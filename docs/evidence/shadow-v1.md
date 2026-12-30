# Stateless shadow turn verification

`TestShadowQuickStart` builds and runs the normal `xp-shadow` binary. It
runs the marked shell blocks in the [quick start](../shadow.md) with disposable
HTTP runtime, registry, serving-state, and OTLP fixtures. All bindings and
credentials are provided through external configuration.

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

The fixture confirms the protocol and operator workflow. Qualification with
governed ThinkPixel serving, an isolated AR deployment, and its trace backend
remains open.
