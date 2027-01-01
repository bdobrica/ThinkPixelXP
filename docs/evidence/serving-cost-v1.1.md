# Serving cost verification

Date: 2027-01-01

The [quick start](../serving-latency.md#quick-start) ran verbatim with disposable
PostgreSQL, the production `xp-control` and `xp-shadow` commands, and an external
runtime fixture. It sent one production-purpose request per arm through
`POST /v1/turns`. Both arms reserved 30 USD micros against a cap of 40. The
terminal receipts supplied separate measured amounts.

After both serving lanes exited, the browser opened the original iteration
and showed the following retained measurements.

| Arm | Mean duration | Total measured cost | Executions with cost |
| --- | ---: | ---: | ---: |
| Control (A) | 400 ms | 10 USD micros | 1 |
| Candidate (B) | 650 ms | 25 USD micros | 1 |

A newer iteration with the same pipeline pins showed zero measurements. The
default 1.0.0 API still returned the original latency summary shape. The 1.1.0
summary returned cost only for arms with retained cost. The PostgreSQL check
covered mixed receipt versions, zero cost, an exact sum above JavaScript's safe
integer range, exact retries, and rejection of changed measurements for the
same execution ID.

`make verify-experiment-browser`, `make verify-postgres`, and `make verify`
passed. The aggregate gate passed on rerun after an intermittent failure in
`TestOTelTraceAssignmentDrillDown`. The cost check used synthetic runtime
receipts in a disposable environment.
