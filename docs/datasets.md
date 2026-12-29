# Preparing offline datasets

The [dataset contract](contracts/datasets.md) provides scenario inputs, fixture
references, expected state/outcomes, per-trial caps, trial counts and provenance.
Snapshots embed verified fixture bytes so later loads do not depend on their source
objects. The [Go builder/loader](../datasets/datasets.go) uses a replaceable scoped
blob port; the CLI uses the existing S3 adapter. No offline execution starts here.

## Prepare and publish

1. Configure a private bucket and scope using the [storage guide](storage.md).
2. Upload a complete synthetic/redacted initial-state fixture with `xp-storage put`.
3. Copy the [example draft](../contracts/datasets/v1/draft.example.json), set the
   independently authorized scope and immutable fixture digest, then fill in task
   inputs, expected data, limits and provenance. The example's digest is for the
   two exact bytes `{}` (without a newline); substitute your uploaded digest.
4. Create the snapshot:

   ```sh
   go run ./cmd/xp-datasets create /absolute/path/to/draft.json
   ```

   The command writes a self-contained snapshot to S3 and prints only the proposed
   DatasetMetadata JSON. It does not print scenario/fixture bodies or credentials.
   Save the metadata using your trusted operator tooling, review it, then POST it
   to the existing scoped `/v1/organizations/{org}/projects/{project}/environments/{env}/datasets`
   endpoint with the authorization procedure in the [control guide](control-plane.md).
5. Keep the snapshot under retention along with the resulting offline evidence.
   No API in this slice deletes it. A failed registry publication can leave an
   unreferenced snapshot; do not bypass the retention policy to clean it up.

The CLI requires `XP_ORGANIZATION_ID`, `XP_PROJECT_ID`, `XP_ENVIRONMENT_ID` and the
existing `XP_S3_*` configuration. It uses a two-minute operation deadline. Storage
is scoped by trusted configuration, never by a draft claiming a different tenant.
No registry POST is automated, and S3 is not a replacement dataset registry.

## Go integration

Construct `datasets.Service{Scope: authorizedScope, Blobs: scopedBlobAdapter}`.
Call `Create(ctx, draftBytes)` to prepare metadata, or `Load(ctx, publishedMetadata)`
to validate/load a published snapshot. Obtain that metadata through an authenticated
registry read first; Load cannot authenticate a caller or prove publication itself.
`datasets.Decode` also verifies retained snapshot bytes completely offline.

Use `contracts.Validate(datasets.Schema + "Scenario", scenarioBytes)` for standalone
structural validation. Cross-scenario uniqueness, scope agreement and fixture
closure are additionally checked by the builder/loader. Each successful load returns
fresh maps. A runner must create independent trial environments and avoid sharing
mutable state between trials; loading the same immutable inputs alone is not a
sandbox or reset protocol.

Verification: `make verify PYTHON=.venv/bin/python` and `make verify-storage`.
The latter now includes a synthetic dataset round trip in its disposable RustFS
instance. The 1 MiB snapshot limit is deliberate; larger collections need an
explicit future sharding/retention protocol rather than silently dropping fixtures.

Use the [offline runner](offline.md) after publication to compare two pipeline
versions on one scenario. The runtime adapter owns environment preparation and
cap enforcement. Provenance and expected outcomes remain data, not measurements
or Run authority.
