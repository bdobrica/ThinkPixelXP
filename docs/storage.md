# S3 storage and local RustFS

See the [storage contract](contracts/storage.md) for key layout, tenant isolation,
retention obligations and limits. Both `xp-control` and ledger-enabled `xp-events`
accept `XP_ARTIFACT_BACKEND=s3`; the default remains `directory` with
`XP_ARTIFACT_ROOT`. S3 errors never trigger directory fallback. No bucket is created
implicitly at service startup and no existing artifacts are moved automatically.

## Local development

Docker Compose's opt-in `storage` profile pins RustFS `1.0.0-rc.5`, a development
release candidate. Ports 9000 (S3) and 9001 (console) bind only to loopback. Objects
persist in `xp-rustfs-data`; container logs are ephemeral. Credential files are
mandatory; missing files fail startup rather than selecting public defaults.

Generate unique credentials outside the repository, then retain that directory
securely for subsequent starts. Do not enable shell tracing or commit the files.

```sh
export XP_RUSTFS_SECRETS_DIR="$(bash scripts/storage_credentials.sh)"
export XP_S3_ACCESS_KEY_FILE="$XP_RUSTFS_SECRETS_DIR/access_key"
export XP_S3_SECRET_KEY_FILE="$XP_RUSTFS_SECRETS_DIR/secret_key"
export XP_S3_ENDPOINT=http://127.0.0.1:9000
export XP_S3_REGION=us-east-1
export XP_S3_BUCKET=xp-development
export XP_S3_PATH_STYLE=1
export XP_S3_ALLOW_LOOPBACK_HTTP=1
docker compose --profile storage up -d rustfs
curl --fail http://127.0.0.1:9000/health/ready
go run ./cmd/xp-storage create-bucket
```

Wait for readiness before provisioning. `create-bucket` is an explicit operator
command, not a generic ownership check; it refuses an existing/inaccessible bucket.
Run it once against the intended unused bucket, with provisioning serialized by
the operator (the preflight and creation are not an atomic operation).
One bucket is sufficient: tenant isolation is by authorized prefixes, not by hash
deduplication. Do not delete the volume to repair a connection/credential problem.

The generator makes a 0700 host directory and 0600 client files. Read-only 0444
server copies inside that protected directory allow RustFS UID 10001 to read the
Docker file mounts without running as root. Keep the enclosing host directory
private; protect Docker access. Rotate both copies together and restart the server
and clients. On WSL, generate files in the Linux filesystem so POSIX permissions
are effective. Temporary-directory credentials require secure persistence before
host cleanup/reboot; losing them is not a reason to discard object data.

Upload exact immutable bytes and use the printed digest in ArtifactReference:

```sh
export XP_ORGANIZATION_ID=demo
export XP_PROJECT_ID=experiment
export XP_ENVIRONMENT_ID=development
go run ./cmd/xp-storage put /absolute/path/to/immutable-artifact.json
export XP_ARTIFACT_BACKEND=s3
# Start xp-control or ledger-enabled xp-events with their remaining configuration.
```

The CLI prints only the digest, never artifact content, credentials or signed URLs.
Publication still checks scoped references and exact bytes. For directory-to-S3
migration, copy all needed artifacts in each authorized scope using unchanged
bytes, verify them and test publication/replay before switching configuration.
Do not rewrite historical digests or rely on locator fallbacks.

## Configuration and production boundary

| Variable | Meaning |
| --- | --- |
| `XP_ARTIFACT_BACKEND` | `directory` (default) or `s3`; unknown values fail. |
| `XP_S3_BUCKET`, `XP_S3_REGION` | Explicit bucket and region; no ambient discovery. |
| `XP_S3_ENDPOINT` | Optional trusted custom S3 endpoint; omit for regional AWS S3. |
| `XP_S3_PATH_STYLE` | `1` for RustFS/path-style backends; otherwise virtual hosted. |
| `XP_S3_ALLOW_LOOPBACK_HTTP` | `1` permits HTTP only for literal loopback IPs. |
| `XP_S3_ACCESS_KEY_FILE`, `XP_S3_SECRET_KEY_FILE` | Required private regular files; contents are not environment values. |
| `XP_S3_SESSION_TOKEN_FILE` | Optional private temporary-session token file. |

File credentials are loaded at startup and require restart to rotate. Embedded
Go integrations can provide an IAM role credentials provider to `s3.New`; no
implicit credential chain, endpoint environment override, custom root CA or TLS
verification bypass is configured by the CLI. Production services must use scoped
non-root identities and the [tenant policy](contracts/storage.md#retention-and-tenant-isolation).
Current service startup enables reads, not deletion hooks or public presigning.

The offline runner can [retain trajectory summaries](offline.md#retrieve-retained-trajectory-summaries)
using the same S3 settings. Enable retention with `XP_OFFLINE_RETAIN_TRAJECTORY=1`
and grant conditional `PutObject` alongside `GetObject` in the scoped `artifacts`
prefix. Retrieval needs only `GetObject` in that prefix.

## Compatibility gates

```sh
make verify-storage
make verify PYTHON=.venv/bin/python
```

The storage gate creates a disposable RustFS instance, ephemeral credentials and
synthetic data. It checks immutable upload/retry, verified reads, HEAD, paginated
prefix listing, same-hash cross-scope isolation, signed GET, default deletion denial
and retention-authorized deletion. It stops only its own container and removes its
exact temporary credential files. No production bucket is contacted.

To qualify AWS S3 or another backend, first provision an explicitly dedicated test
bucket and configure the variables above (omit custom endpoint/loopback/path-style
settings for ordinary AWS S3), then run:

```sh
make verify-storage-external
```

This is opt-in and performs writes/deletes: credentials need GetObject, PutObject,
HeadObject's GetObject permission, DeleteObject and scoped ListBucket permissions
for synthetic `xp-compat-*` organizations. Each run uses a cryptographically random
scope and deletes only its exact synthetic keys, never the bucket or existing
objects. Versioned buckets may retain test versions/delete markers; prefer an
unversioned disposable test bucket. The gate does not certify production IAM,
Object Lock, backups, HA, multipart throughput or reference-retention coordination.

Implementation references: [AWS S3 checksums](https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/s3-checksums.html),
[AWS endpoint configuration](https://docs.aws.amazon.com/sdk-for-go/v2/developer-guide/configure-endpoints.html),
[RustFS credential files](https://docs.rustfs.com/en/operations/credentials), and
[pinned RustFS release](https://github.com/rustfs/rustfs/releases/tag/1.0.0-rc.5).
