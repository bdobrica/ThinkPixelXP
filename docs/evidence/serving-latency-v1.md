# Serving latency verification

Date: 2027-01-01

The [serving latency quick start](../serving-latency.md#quick-start) publishes a
synthetic A/B iteration and provisions one protected lane per arm. The browser
acceptance runs the guide's shell block verbatim with disposable PostgreSQL,
the normal `xp-control` and `xp-shadow` commands, and an external runtime
fixture. Each lane handles one production-purpose `POST /v1/turns` request
and the fixture makes its reservation through the normal breaker endpoint.

The lanes use independent credentials and locally retain their assignments.
Both use the same published snapshot and eligibility artifact. The runtime
checks the configured scope, manifest and pipeline before reporting duration.

| Arm | Published pipeline | Mean duration | Measured executions |
| --- | --- | ---: | ---: |
| Control (A) | `support v1` | 400 ms | 1 |
| Candidate (B) | `support v2` | 650 ms | 1 |

The browser reads the retained counts after both serving lanes exit. A newer
iteration with the same pipeline pins shows zero measurements. The test checks
scope authorization on the reader and that the receipt writer cannot read
the result. The PostgreSQL integration checks exact retries, conflicts on
changed duration or pipeline, and aggregation without duplicate measurements.

`make verify-experiment-browser`, `make verify-postgres`, and `make verify`
passed. The aggregate gate passed on rerun after an intermittent failure in
`TestRepeatedSpansThroughLedger`.

This verification uses synthetic runtime receipts in a disposable environment.
