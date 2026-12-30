# Container release verification

`make verify` passed with the repository's Python development requirements and
the Go race detector. `actionlint` validated the GitHub Actions workflow.

The production Dockerfile built and loaded one image index for Linux amd64 and
arm64. The [container smoke check](../container.md#try-it-locally) passed on
amd64 natively and on arm64 with a temporary QEMU mount. Both runs used the
unchanged image's `xp-statistics analyze` binary as UID and GID `65532`, with
network access disabled and the synthetic plan and projection mounted
read-only. Each preview accounted for all 400 assignments and reported
`evidence_not_closed`. Both images rejected the retired `xp-statistics aa`
command. The release image's executable directory contained the nine XP
production commands.

A push to a disposable loopback registry preserved the multi-platform digest.
The workflow's manifest check resolved both Linux architectures at that digest.
The first tagged GitHub Actions run and authenticated Quay push remain open.
