# Phase 8 deployment verification

On 2027-01-01, the [Compose and Kubernetes quick starts](../container.md)
qualified the published `v0.1.0-rc.5` multi-platform manifest:

```text
quay.io/bdobrica/thinkpixelxp@sha256:b9613c13869afa4d647f525b9b767e4f9ad6daaef07a68b8a74bfbe24698c72d
```

- The disposable Compose project used PostgreSQL 16.13, distinct database
  migration and runtime roles, PostgreSQL TLS verification, and HTTPS on the
  loopback listener. It published `compose-check` separately under four
  identities with the same experiment ID. Changing just the organization,
  project, or environment returned HTTP 403 with the first scope's token.
  Each scope's token read its own experiment after the container restarted.
  The project and its volume were removed.
- The homelab run used temporary namespace `xp-deploy-9a5414db3bb5`. The
  PostgreSQL and artifact PVCs both bound to `xp-shadow-scratch-ssd`.
  The migration Job completed, the control plane connected to PostgreSQL over
  authenticated TLS using its runtime role, and its Kubernetes image ID
  matched the published digest. The HTTPS registry accepted a scoped write,
  denied a different environment, and returned the original record after
  rollout restart. The test namespace was deleted.

Phase 8 source features were exercised through their current production CLIs
in the browser and repository acceptance suites. The deployment checks above
used the previously published image to qualify the manifests and registry path.
