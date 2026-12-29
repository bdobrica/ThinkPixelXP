# Offline comparison v1 verification

Date: 2026-12-29. Go 1.26.0, Python 3.13, and disposable PostgreSQL 16.13.

- `make verify-offline` passed. The acceptance test ran the shell example from the
  [operator quick start](../offline.md#quick-start) verbatim with the production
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
on the homelab with an external runtime fixture. Live governed A/B execution
remains open.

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
Live model, Kata and hosted governance qualification for this adapter remains open.
