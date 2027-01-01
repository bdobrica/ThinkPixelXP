# Serving failure trace verification

Date: 2027-01-01

The [serving quick start](../serving-latency.md#quick-start) ran verbatim with
production `xp-control` and `xp-shadow`, disposable PostgreSQL, and a synthetic
runtime. One production-purpose request per arm used `POST /v1/turns`. The
control returned its reply and the candidate returned HTTP 502
after a valid failed terminal receipt.

After both lanes exited and Iteration 2 was published, Chromium opened the
candidate's failed count on Iteration 1. The panel showed the execution ID
observed by the runtime. The link opened the matching trace ID and span ID at
the disposable Jaeger-compatible route. The backend fixture checked both IDs
against the span saved by the runtime fixture and required the navigation to
carry neither an XP authorization header nor a referrer. The completed
control and the newer iteration had empty failure pages.

`make verify-experiment-browser`, `make verify-postgres`, and `make verify` passed. The
PostgreSQL check covered historical receipts without traces, exact retries,
conflicting span IDs for the same execution, and pagination.

## Completed and failed execution drill-down

The extended quick start used the same serving requests. After both lanes
exited, Chromium opened the control's **Completed** count and the
candidate's **Failed** count on Iteration 1. Each selection showed the
corresponding execution ID in the shared panel. Both links opened their
distinct recorded spans in the disposable Jaeger-compatible backend.
Iteration 2 had no outcomes and the panel closed when switching to it.

The scoped endpoint rejected anonymous requests, write-only credentials,
and reads outside the credential's environment. PostgreSQL coverage verified that
the completed list includes the earlier explicit outcome without a trace
and excludes receipts that predate outcome collection.
