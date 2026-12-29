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
