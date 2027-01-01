# Serving outcome verification

Date: 2027-01-01

The [quick start](../serving-latency.md#quick-start) ran verbatim with disposable
PostgreSQL, the production `xp-control` and `xp-shadow` commands, and an
external runtime fixture. It sent one production-purpose request per arm to
`POST /v1/turns`. The control returned its reply and the candidate returned
HTTP 502 with `control turn unavailable` after a valid failed runtime receipt.

The browser read the original iteration after both serving lanes exited.

| Arm | Completed | Failed | Failure rate |
| --- | ---: | ---: | ---: |
| Control (A) | 1 | 0 | 0% (0 of 1) |
| Candidate (B) | 0 | 1 | 100% (1 of 1) |

The newer iteration with the same pipeline pins showed zero retained outcomes
and no failure rate. The completed control retained its measured latency and
cost. The browser check exercised the 1.0.0, 1.1.0, and 1.2.0 API responses.
PostgreSQL compatibility checks verified that duplicate reports count once,
conflicting outcomes for the same execution are rejected, and older receipts
contribute to measurements without entering the failure-rate denominator.

`make verify-experiment-browser`, `make verify-postgres`, and `make verify`
passed. The cost and outcome measurements came from synthetic runtime receipts.
