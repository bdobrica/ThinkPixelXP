# Dataset/scenario verification evidence

Date: 2026-09-12

Implementation: [ADR 0011](../adr/0011-dataset-scenario-snapshots.md),
[contract](../contracts/datasets.md), [guide](../datasets.md).

Executed successfully:

- Focused `go test -race ./datasets ./contracts`.
- `make verify PYTHON=.venv/bin/python`: assignment-vector drift check, 27 Python
  tests (including portable Scenario/Draft/Snapshot schema validation and limits),
  all Go race tests, vet and formatting. Historical wire fixtures remain unchanged.
- `make verify-storage`: existing S3 conformance plus real dataset fixture upload,
  snapshot creation, verified readback and metadata-bound loading against disposable
  RustFS `1.0.0-rc.5`. Temporary credentials and the test container/data were cleaned
  up by the gate; no production service/bucket was changed.
- Diff whitespace review with the pre-existing user-owned PLAN CRLF change excluded
  from the implementation commit.

Go tests cover repeatable snapshot identity and existing metadata compatibility;
loading retained fixture bytes after source deletion; bad releases/unknown fields,
duplicate scenarios, foreign scope, invalid caps, corrupt/missing/duplicate fixture
bundles, corrupt stored snapshots, missing source/storage failure, ignored locators,
metadata identity mismatch, canceled preparation and oversized drafts.

Not qualified: AWS/another backend, a live authenticated registry publication,
production retention workers/backup restore, large-dataset throughput or executing
offline trials. The CLI is built/vetted by the aggregate gate; its command-line
workflow was not separately invoked against a live control plane. No migration or
new dependency was introduced. Run/cap enforcement and environment equivalence
remain the next runner work, not a property established by these dataset tests.
