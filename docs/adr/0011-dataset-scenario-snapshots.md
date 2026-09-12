# ADR 0011: Self-contained offline dataset snapshots

Status: Accepted

Date: 2026-09-12

## Decision

Publish a separate dataset/scenario contract `1.0.0`. Preserve existing
DatasetMetadata and ArtifactReference wire shapes and the control plane's generic
artifact verification. The new consumer explicitly checks snapshot media type,
release, scope and metadata identity; old opaque dataset artifacts remain valid
registry records but are not implicitly interpreted as the new format.

Each scenario contains JSON input, an immutable initial-state fixture reference,
JSON expected state/outcomes, per-trial turn/tool/cost caps, trial count and
provenance. These are data, not executable assertions, Run authority or implemented
budget enforcement. Execution, fixture interpretation and evaluation stay behind
future runner/environment/evaluator adapters. Scenario identity within a run is
the scoped snapshot digest plus scenario ID; scenario versions are retained
author-supplied provenance, not a new globally authoritative scenario registry.

Build a bounded, self-contained snapshot by verifying and embedding exact fixture
bytes once per digest alongside the scenarios. This avoids requiring a new
cross-store reference transaction or a live mutable fixture source for offline
reconstruction. Initial snapshots are at most 1 MiB, including base64 overhead,
matching the existing ledger reference-retention bound. Larger datasets require
an explicit future sharding/streaming and retention protocol.

Store the complete snapshot in the scoped immutable artifacts namespace. Verify
its readback before returning metadata for explicit authenticated publication.
No publication, deletion, expiry, runtime execution or data collection happens
implicitly. Failed publication may leave an unreferenced immutable artifact;
cleanup is still retention-gated under ADR 0010, never an automatic rollback delete.

## Consequences

Retaining the snapshot retains its scenario data and fixture bytes together.
Production retention policy must protect that artifact and its backups for all
referencing offline evidence; the existing no-delete default is unchanged. This
does not retain pipeline/model/runtime artifacts on behalf of other components.
Fixture bytes must be self-contained data, not an instruction to fetch dependencies.

Provenance is publisher-supplied lineage, not authentication or proof of redaction.
Only synthetic/curated/redacted, non-personal, secret-free inputs are permitted;
publishers remain responsible for content review. Arbitrary locators are ignored
and removed during preparation. No new dependencies or existing schema migrations
are required. Runner orchestration and enforcing equivalent A/B initial state and
per-trial caps remain separate work.
