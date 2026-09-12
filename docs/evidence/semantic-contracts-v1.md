# Semantic contracts v1 verification

Date: 2026-09-12

Scope: TODO.md's P0 semantic contracts section. The implementation contains
versioned JSON Schemas, normative lifecycle/reference rules, a compatibility
policy, and synthetic conformance fixtures. No SDK or services are implemented.

Validation performed:

- `make verify PYTHON=.venv/bin/python`: 9 tests passed, including Draft 2020-12
  schema validation and 14 valid JSON fixtures.
- Negative cases exercise missing identities/scope, unsupported versions and
  purposes, unknown fields, invalid digests, timestamps and trace IDs, invalid
  feedback values, incomplete evaluator provenance, and failed evaluations with
  scores. Positive variants exercise all randomization units and execution purposes.
- Fixture checks cover A/B allocation totals, pipeline references, assignment
  correlation, and analysis-unit agreement.

The timestamp rejection test initially exposed the validator's optional format
dependency; `rfc3339-validator` is now explicitly included and that test passes.

Not verified: live providers, artifact resolution/digest retrieval, SDK hashing,
control-plane publication, ledger deduplication, cross-tenant authorization,
workflow persistence, migrations, or statistical analysis. Those implementations
do not exist yet. Fixture reference checks are not runtime enforcement. Placeholder
digests and locators in examples describe synthetic artifacts and are not fetched.
