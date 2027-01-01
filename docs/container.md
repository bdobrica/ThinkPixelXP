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
