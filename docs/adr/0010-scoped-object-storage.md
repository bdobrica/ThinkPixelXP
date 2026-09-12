# ADR 0010: Scoped immutable blobs behind the S3 port

Status: Accepted

Date: 2026-09-12

## Decision

Add a narrow Go object-storage port with a standard S3 adapter. RustFS is the
development backend; backend compatibility is established by the same opt-in test
suite against a dedicated bucket. The official AWS SDK for Go v2 supplies SigV4,
S3 request serialization, bounded retries and presigning; these are the concrete
reasons for the new dependency. No RustFS administration API enters domain code.

Bind storage handles to an independently authorized organization/project/environment.
Use the versioned, case-preserving key layout in the [storage contract](../contracts/storage.md).
ArtifactReference resolution ignores locators and uses only the scoped digest in
the artifacts family. Equal hashes never imply cross-tenant retrieval authority.

Validate exact-byte SHA-256 before bounded single-part upload. Create with
`If-None-Match: *`; do not fall back to overwrite on incompatible backends. An
existing object is an idempotent retry only after a verified read. Verify reads
before exposing bytes. Listing and HEAD are metadata, not artifact integrity or
publication evidence. Signed GET is an optional short-lived bearer capability;
signed PUT is not exposed because it bypasses upload validation. Current services
do not expose a signing HTTP endpoint.

Deletion is disabled by default. A trusted retention lease must protect retention
deadlines, legal holds and live references, excluding concurrent publication until
the delete completes. XP does not infer deletability from age, traces or derived
indexes. Automatic lifecycle expiry and production garbage collection are not
implemented. Service credentials must not have deletion/administration authority.

Preserve the directory artifact backend as the default. S3 selection is explicit
and never silently falls back to a different custody path. Control publication
continues verifying references and bytes; ledger backend failures retain the old
projection while absent objects remain missing references. No object operation is
added to Decide, and no inbox, outbox or breaker state is moved to object storage.

## Consequences

Existing published schemas, API payloads and digests are unchanged. Switching a
deployment requires copying exact artifact bytes into the new scoped layout and
verifying availability before switching, not rewriting references. The initial
64 MiB bounded API is not a streaming/multipart dataset engine. Production IAM,
encryption, backups, retention coordination and backend qualification remain
deployment responsibilities. XP does not become Marketplace or runtime authority.
