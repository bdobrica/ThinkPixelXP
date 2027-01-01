# Running the Go control plane

Use Go 1.26.0+, PostgreSQL 16+, and the existing Python/Node development tools for
the complete verification gate. Architecture and HTTP semantics are documented in
[the control-plane contract](contracts/control-plane.md) and
[ADR 0003](adr/0003-control-plane.md).

## Configuration

The executable reads these environment variables:

| Variable | Meaning |
| --- | --- |
| `XP_DATABASE_URL` | PostgreSQL connection string; use a runtime role and TLS outside local development. |
| `XP_CREDENTIALS_FILE` | Protected external JSON file containing scoped service credentials. |
| `XP_ARTIFACT_BACKEND` | `directory` (default) or opt-in `s3`; see the [storage guide](storage.md). |
| `XP_ARTIFACT_ROOT` | Required for directory mode: trusted organization/project/environment/digest-hex hierarchy. |
| `XP_ANALYSIS_PLAN_FILE`, `XP_ANALYSIS_PROJECTION_FILE` | Optional pair of trusted input files for the [experiment overview](experiments.md). Restart to load a new preview. |
| `XP_SERVING_TRACE_UI_URL` | Optional trusted Jaeger base URL for [serving execution trace links](serving-latency.md#enable-collection). |
| `XP_LISTEN` | Bind address; defaults to `127.0.0.1:8080`. |
| `XP_TLS_CERT_FILE`, `XP_TLS_KEY_FILE` | TLS serving certificate and private-key paths. |
| `XP_ALLOW_LOOPBACK_HTTP=1` | Explicit local-development exception; binding must be a loopback IP. |

Each credentials-file entry contains `token` (at least 32 characters of generated
entropy), `actor_id`, `scope` with the three scope IDs, and `write` (boolean).
The file is an array. Keep it outside the repository, restrict filesystem access,
and supply it through deployment secret management. The service retains token
digests for lookup and never logs the file or connection string. A read-only
credential can fetch snapshots and published definitions but cannot create scope
or publish/control experiments. Restart the process after credential rotation.

Artifact filenames are lowercase SHA-256 hex without the `sha256:` prefix:
`XP_ARTIFACT_ROOT/{organization_id}/{project_id}/{environment_id}/{digest_hex}`.
The directory hierarchy must be trusted and not tenant-writable. Files must contain
the exact immutable bytes named by the reference. Configure retention outside the
request path. This directory adapter does not upload artifacts. The optional
[S3 adapter](storage.md) uses the same artifact port, ignores locators, and verifies
scoped immutable bytes; `xp-storage put` uploads before publication. Backend errors
do not trigger fallback to a different storage path.

## Migrate and start

Supply configuration through your shell/deployment secret manager, then run:

```sh
go run ./cmd/xp-control migrate
go run ./cmd/xp-control
```

The migration uses its own transaction/advisory lock and records applied versions
in `public.xp_migrations`. Run it against the XP-owned database with the migration
role; switch `XP_DATABASE_URL` to the runtime role before serving. The runtime
needs schema USAGE, SELECT on XP tables, INSERT on registry/snapshot/audit tables,
INSERT on identity tables, UPDATE on `xp.environments` for scoped row locks,
INSERT/UPDATE on `xp.operational_state`, INSERT on `xp.serving_latency` when
ingesting [serving telemetry receipts](serving-latency.md), and USAGE on the audit
identity sequence.
It does not need schema ownership, migration-table access, DELETE, or TRUNCATE.
Back up this database before introducing future migrations. There is no destructive
down migration in this initial release.

Create an authorized scope with PUT to the scoped API root. Publish evaluator,
pipeline, and metric definitions before publishing an iteration that references
them. Use the [OpenAPI document](../contracts/control/v1/openapi.json) for exact
paths/payloads. Iterations start paused at zero traffic; explicitly set the active
iteration's state and enrollment percentage to enable decisions.

## Go SDK integration

Use `sdk/go/localstore.Open` with a protected application-owned local database
file. Pass the handle as `assignment.Options.Store` and as `config.Options.Cache`.
Construct `config.New` with the scope-bound assignment client, HTTPS snapshot
endpoint, token-provider callback, and a cache-authentication key from external
secret management. Call `Bootstrap` to restore authenticated cached configuration,
then run `Run(ctx, interval, onError)` in a background goroutine, or call `Poll`
from your existing configuration scheduler. Neither bootstrap nor Decide calls
the control plane. Close the local store only after all clients stop using it.

The base SDKs remain available without these adapters. Python and Node.js consume
the same snapshot contract but do not yet ship equivalent persistence/polling
adapters. The [SDK guide](sdk.md) documents the shared decision interface.

## Verification

```sh
make verify PYTHON=.venv/bin/python
make verify-postgres
```

The first target validates schemas, all three assignment SDKs, Go service/adapter
unit tests, race checks, vet, and formatting. PostgreSQL integration is explicitly
skipped without `XP_TEST_DATABASE_URL`; it is not replaced by mock database tests.
The second target creates an isolated PostgreSQL 16.13 Docker container bound to
an ephemeral loopback port, runs real migrations/publication/restart tests, and
stops/removes that container on exit. It uses temporary trust authentication only
inside this disposable test setup; no production database or credential is used.
Do not point the integration environment variable at a production database.
