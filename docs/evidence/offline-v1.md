# Offline comparison v1 verification

Date: 2026-12-29. Go 1.26.0, Python 3.13, and disposable PostgreSQL 16.13.

- `make verify-offline` passed. The acceptance test built and invoked the ordinary
  `xp-offline` CLI. It prepared a repository-format scenario snapshot, published it
  with two pipeline versions and the deterministic evaluator via the authenticated
  control API, and removed the separate source fixture before the comparison.
- The CLI obtained one terminal result per arm through the external runtime fixture.
  The fixture checked the scope, bearer credential, starting bytes, trial limits,
  deadline, and pipeline version. The control matched expectations and the
  candidate produced a completed `false` score. The saved dispatch identities
  matched the summaries. Saved evaluation bodies matched the durable ingress
  records byte for byte and reconciled as valid offline evidence with zero online
  analysis units.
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
