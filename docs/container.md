# ThinkPixelXP container

The image at `quay.io/bdobrica/thinkpixelxp` supports Linux amd64 and arm64.
It runs as UID and GID `65532`. The default command is `xp-control`. To run
another XP command, pass its name and arguments after the image reference.

## Try it locally

From the repository root, with Docker and Buildx, Go 1.26 and Python 3 installed:

```sh
docker buildx build --load --tag thinkpixelxp:local .
bash scripts/test_image.sh thinkpixelxp:local
```

The check generates a disposable A/A plan and projection on the host. It mounts
them read-only and runs `xp-statistics analyze` from the image. Expect
`Container preview verified` for your platform. The preview accounts for all
400 assigned subjects and reports `evidence_not_closed`.

## Run a published image

Use the digest from the release workflow's summary for repeatable deployments.
The image contains the existing XP service and operator commands. Run each
service as its own container and supply its regular environment variables,
configuration and secret files at runtime. Make those files readable to the
container user and mount any required writable state paths. Configure the
service's listener and TLS before exposing it on a container network.

- `xp-control` serves the [registry and control plane](control-plane.md).
- `xp-events` runs the [event backbone](event-backbone.md).
- `xp-shadow` runs the [shadow serving adapter](shadow.md) and can protect one
  stateless variant behind [serving workers that share a circuit breaker](breakers.md#quick-start-for-two-serving-workers-and-operator-resume).
- `xp-offline`, `xp-offline-thinkpixel`, `xp-datasets`, `xp-storage`,
  `xp-analytics`, and `xp-statistics` run their corresponding operator workflows.
  See the [offline quick start](offline.md) for request and results mounts.

For example, with `IMAGE` set to the published digest reference and an
operator-managed env file for the migration role:

```sh
docker run --rm --env-file ./xp-migrate.env "$IMAGE" xp-control migrate
```

This applies the [control-plane migrations](control-plane.md) to the PostgreSQL
database identified by `XP_DATABASE_URL` in the env file. Run the serving command
with its own runtime-role configuration.

## Docker Compose quick start

From the repository root, with Docker Compose v2, Bash, OpenSSL, curl, and
jq, run the disposable deployment check using the published image digest from
`compose.yaml`:

```sh
bash scripts/test_compose.sh
```

Expect `Compose migration, scoped registry and restart verified`. The check
creates its own PostgreSQL volume, configures authenticated TLS, publishes the
same experiment ID under four distinct scopes, restarts the server, and checks
that each credential sees its own record. It removes its temporary project and
volumes on exit. Pass another image reference as the script's sole argument to
check that image instead.

For a persistent developer environment, use the `control` profile of
[`compose.yaml`](../compose.yaml). Set `XP_DEV_CONFIG_DIR` and `XP_DEV_ARTIFACTS`
for the host configuration and artifact directories. They default to
`.local/xp` and `.local/xp/artifacts`. Start with these files in the configuration
directory:

| File | Contents |
| --- | --- |
| `postgres-password` | Generated password for the development PostgreSQL owner `xp_dev`. |
| `postgres-tls.key`, `control/db-ca.crt` | PostgreSQL server key and a directly trusted certificate for DNS name `postgres`. |
| `control/tls.crt`, `control/tls.key` | XP HTTPS certificate and key for the host name the browser uses. |
| `control/credentials.json` | [Scoped control credentials](control-plane.md#configuration) for registry users. |
| `runtime.env` | Runtime `XP_DATABASE_URL` with `sslmode=verify-full` and `sslrootcert=/xp/config/db-ca.crt`. |

The host configuration directory should be private. Make files in `control/`
readable by container UID 65532, and mount the prepared artifact directory
read-only. Use distinct database roles for migration and runtime. In a shell
with the migration connection string loaded in `XP_DATABASE_URL`, run:

```sh
docker compose --profile control up -d --wait postgres
docker compose --profile control run --rm --no-deps -e XP_DATABASE_URL xp-control xp-control migrate
# Grant the runtime role the documented XP table permissions before starting it.
docker compose --profile control up -d xp-control
```

Open the configured HTTPS host on port 8443. `XP_CONTROL_PORT`,
`XP_POSTGRES_PORT`, and `XP_IMAGE` override the development ports and image
reference. Use the existing Compose services for NATS, ClickHouse, and the
OpenTelemetry Collector, and the `storage` profile for RustFS. Those services
retain their own guides and external credential setup.

## Kubernetes quick start

The [`xp-control` Deployment](../deploy/kubernetes/control.yaml),
[ClusterIP Service](../deploy/kubernetes/service.yaml),
and [migration Job](../deploy/kubernetes/migrate.yaml) use the same commands as
the image quick start. They default to the qualified published digest. Use
operator-managed PostgreSQL, separate database roles, and an SSD-backed CSI
claim for the artifacts. Prepare these namespace-local resources:

| Resource | Required keys or content |
| --- | --- |
| Secret `thinkpixelxp-database-migrate` | `url` for the migration role. |
| Secret `thinkpixelxp-database-runtime` | `url` for the runtime role. |
| Secret `thinkpixelxp-database-ca` | `ca.crt` if the database uses a private CA. Set `sslrootcert=/xp/database-ca/ca.crt` in both URLs when using it. |
| Secret `thinkpixelxp-control-config` | `credentials.json`, `tls.crt`, `tls.key`. Issue the certificate for the hostname clients use. |
| PVC `thinkpixelxp-artifacts` | The trusted [scoped artifact hierarchy](control-plane.md#configuration), readable by UID 65532. |

In the intended namespace, apply the Job, wait for migrations, then apply the
Service and Deployment. Use a new Job name for a later release's migration.
To select a different tested digest, render both manifests with
`kubectl set image --local -o yaml`, using container names `xp-migrate` and
`xp-control` respectively, before applying them.

```sh
kubectl -n "$XP_NAMESPACE" apply -f deploy/kubernetes/migrate.yaml
kubectl -n "$XP_NAMESPACE" wait --for=condition=complete job/thinkpixelxp-migrate --timeout=120s
kubectl -n "$XP_NAMESPACE" apply -f deploy/kubernetes/control.yaml
kubectl -n "$XP_NAMESPACE" apply -f deploy/kubernetes/service.yaml
kubectl -n "$XP_NAMESPACE" rollout status deployment/thinkpixelxp-control --timeout=120s
kubectl -n "$XP_NAMESPACE" port-forward --address 127.0.0.1 service/thinkpixelxp-control 8443:8443
```

For a disposable cluster acceptance, run `bash scripts/test_kubernetes.sh
SSD_STORAGE_CLASS` with a Delete-reclaim SSD-backed CSI class. The script uses
the current Kubernetes context. It creates a distinct temporary namespace,
qualifies migration and HTTPS registry access, restarts XP and verifies the
record is retained, then deletes the test namespace. It needs Bash, curl,
OpenSSL, Python 3, and permission to create those test resources.

## Publish a version

Add repository Actions secrets `QUAY_USERNAME` and `QUAY_PASSWORD` for a Quay
account with write access to `bdobrica/thinkpixelxp`. The
[workflow](../.github/workflows/container.yml) runs `make verify` and tests both
platforms before authenticating to Quay. Push a release tag beginning with
`v` and a digit, for example `v0.1.0-rc.1`, on the commit to release. The
workflow pushes the tested image under that exact tag and records its
multi-platform digest. Pull requests and pushes to `main` run verification.

The source checkout provides the [A/A fixture generator](statistics.md#synthetic-aa-and-verification).
Release and release-candidate images contain the production executables and
their embedded runtime schemas and migrations. Generate qualification fixtures
outside the image and supply them as runtime inputs.
