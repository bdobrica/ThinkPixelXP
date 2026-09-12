# Object storage contract v1

The [Go port](../../objectstore/store.go) and [ADR 0010](../adr/0010-scoped-object-storage.md)
define this adapter contract. Existing semantic `ArtifactReference` wire release
1.0.0 is unchanged. MUST and MUST NOT express normative requirements below.

## Scope and layout

Callers MUST authenticate and authorize scope independently before obtaining or
using a scoped store. A scope field, digest, locator, list cursor or signed URL
does not grant Run authority. Long-lived backend credentials MUST stay in trusted
service configuration, outside agents, manifests, evidence and logs.

Keys use this stable layout (hex is lowercase encoding of exact ASCII ID bytes):

```text
v1/org/{hex(organization_id)}/project/{hex(project_id)}/environment/{hex(environment_id)}/{family}/{sha256_hex}
```

IDs retain semantic v1 validation and case sensitivity. Supported families are
`artifacts`, `datasets`, `fixtures`, `traces`, `evaluations`, and `evidence`.
Families separate storage uses, not authority. Published ArtifactReferences always
resolve under `artifacts`, regardless of `media_type` or `locator`. No locator URL
is fetched. A dataset snapshot referenced through ArtifactReference therefore also
belongs in `artifacts`; the datasets family is available for future staging/use
through this port, not an alternative resolver search path.

Equal bytes in different scopes MUST have independent keys and access checks.
The S3 adapter supports ordinary DNS-style bucket names without dots, access-point
ARNs or directory-bucket features. Bucket and endpoint selection are trusted
operator configuration, never request-body parameters.

## Operations

- `PutObject`: caller supplies family, `sha256:` digest and bytes. Verify exact
  bytes/size before S3, use a SHA-256 transport checksum and conditional creation.
  Never overwrite, normalize JSON/newlines, set public ACLs, or silently weaken
  conditional writes. Verify an existing object's bytes before accepting a retry.
- `GetObject`: bounded read; no bytes are returned until SHA-256 verifies.
- `HeadObject`: key and size only; metadata is not evidence of content integrity.
- `ListObjects`: one family and lowercase digest prefix, 1–1000 objects per page,
  opaque continuation cursor (maximum 8192 bytes). Every response key MUST remain
  inside the requested scoped prefix. Cursors are untrusted pagination hints, not
  capabilities. Listing is diagnostic/derived state, not a registry or proof that
  a reference is published. Concurrent writes can change subsequent pages.
- `DeleteObject`: deny unless the trusted retention port grants a deletion lease;
  release it after the attempt. Repeated authorized deletion is idempotent.
- Optional `PresignGet`: 1 second–5 minutes, exact scoped key only. Authorize the
  recipient before signing. URLs are bearer secrets: never persist/log them in
  artifacts, traces or evidence. Downloaders MUST verify the expected digest;
  direct S3 downloads do not execute XP's verified-read code. Deletion/credential
  revocation can invalidate a URL early. No signed PUT or public signing API exists.

The adapter defaults to 64 MiB per object, with explicit configuration up to
256 MiB. Uploads/reads are bounded, in-memory, single-part operations; callers must
not mutate upload buffers during a call. Existing control/ledger limits remain
stricter where applicable. Multipart, streaming, server-side copy, range reads,
notifications, version selection and automatic garbage collection are deferred.

SDK response errors are redacted to stable invalid/not-found/storage/integrity/
retention classes; cancellation/deadline errors remain distinguishable. Missing
keys are not backend authorization failures. A GET on an unavailable bucket or
service fails as storage unavailable. HEAD's bodyless 404 cannot distinguish a
missing bucket from a missing key and MUST NOT authorize publication or deletion.
Each HTTP attempt is limited to 30 seconds, with at most three SDK attempts;
callers provide an overall context deadline. Redirects and ambient HTTP proxies
are disabled. TLS is required except explicit literal-loopback HTTP development.

## Retention and tenant isolation

`Retention.AcquireDelete` MUST check durable live references, historical retention
obligations and legal holds, and exclude concurrent publication until its returned
release function runs. An age-only check or derived index is insufficient. A
production integration must coordinate every relevant publisher with that lease;
the hook alone cannot make separate registry/S3 transactions atomic. Default
control and ledger configurations cannot delete. Failed/absent hooks deny deletion.
There is no production retention implementation or automatic expiry in this slice.

Deployments MUST deny cross-scope S3 operations independently of application keys.
Give each service only its authorized object prefixes and `ListBucket` conditions
for those prefixes; a multi-scope control service needs the explicit union of its
authorized scopes. Ordinary artifact readers need GetObject only. Uploaders need
conditional PutObject and GetObject for verified retries, not bucket administration,
ACL, overwrite, or deletion powers. Retention workers use separate scoped credentials
and publication coordination. Root RustFS credentials are development provisioning
only, not a production service identity. Private buckets, encryption, audit,
network controls and protected backups are operator responsibilities.

Do not configure lifecycle expiry over referenced evidence/artifacts. S3 versioned
buckets may retain old bytes/delete markers after logical deletion; physical purge,
Object Lock and backup erasure need an explicit separately qualified retention
procedure. The port does not claim to implement those provider-specific controls.

Raw inbox/outbox and breaker files remain in their existing custody systems.
Object storage outage may delay publication, reconciliation and optional payload
capture; it MUST NOT add a network dependency to local assignment or authorize
serving outside existing runtime constraints.
