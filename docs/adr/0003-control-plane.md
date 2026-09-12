# ADR 0003: Transactional publication and local durable SDK adapters

Status: Accepted

Date: 2026-09-12

## Context

The control-plane tasks require PostgreSQL registries, immutable publication,
artifact verification, audited operations, and reliable snapshot distribution.
ADRs 0001 and 0002 require scoped references, stable historical contracts, and no
network dependency on the decision path.

## Decision

Implement a Go control service behind repository, artifact, and authorization ports.
Store canonical versioned documents in separate PostgreSQL registry tables.
Serialize writes per environment with a row lock; commit publication, operational
state, snapshot revision, and audit records in one transaction. Published documents,
snapshots, and audits are append-only. Exact publication retries are no-ops;
conflicting or decreasing entity versions are rejected. New iterations start
paused at zero traffic and require an explicit operational update naming the
expected active iteration. The repository targets Go 1.26.0, matching the other
ThinkPixel components.

Use the existing JSON Schemas to validate incoming documents, then verify their
scoped references and artifact bytes before publication. A scoped filesystem
resolver is the initial replaceable artifact adapter. Dataset metadata is a
separate versioned contract for immutable snapshot references, not a scenario DSL.

Expose a versioned scoped HTTP API with an authorization port. The development
adapter uses service credentials loaded from an external file, granting read/write
access to explicit scopes; it never accepts scope or actor identity as authority
from a request body. TLS is required outside explicit loopback development mode.

Add Go SDK adapters for background authenticated HTTP polling with strong ETags,
HMAC-authenticated local snapshot caching, and bbolt-backed atomic assignment/pin
storage. Cache authentication keys stay outside cache contents. bbolt has one
owning process and supports concurrent clients/goroutines through a shared handle;
applications needing separate processes use separate ownership/sharding or another
local transactional adapter. No remote database is accessed by Decide.

## Consequences

PostgreSQL remains the control-plane authority; SDK caches remain derived data.
Artifact verification cannot prove upstream reproducibility or secret-free content;
publishers remain responsible for the meaning and retention of artifacts. This
change does not implement the event ledger, S3, offline runner, or enterprise RBAC.

Dependencies have concrete local roles: pgx connects the PostgreSQL adapter;
jsonschema/v6 with its documented regexp2 adapter validates published wire definitions
(including existing lookahead patterns) without maintaining a second handwritten
validator; bbolt provides crash-safe local transactions and file locking
for retained assignment facts and cached snapshots. Existing in-memory SDKs and
wire releases remain compatible. Python and Node.js continue to consume the same
snapshots; the new persistence and polling adapters target the primary Go SDK.
