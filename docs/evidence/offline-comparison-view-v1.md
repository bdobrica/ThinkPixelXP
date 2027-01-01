# Offline comparison view verification

Date: 2027-01-01

The acceptance test executed the [offline cost quick start](../offline.md#assert-a-maximum-trial-cost)
with the production `xp-offline` command, disposable PostgreSQL, and a synthetic
runtime reporting 10 and 25 USD micros under the 40 USD micros cap. Both saved
evaluation envelopes matched the bytes accepted by ingress.

After the runner exited, the test executed the
[comparison quick start](../offline.md#open-a-saved-comparison) and opened the
local HTML in Chromium. The browser displayed one side-by-side trial pair and
matched the status, pipeline, evaluator, and score in each saved envelope.

| Arm | Pipeline | Trial status | Evaluator | Score |
| --- | --- | --- | --- | --- |
| Control | `support v1` | Completed | `state-check v5` | true |
| Candidate | `support v2` | Completed | `state-check v5` | false |

A local CLI check exercised repeated trial ordering, a failed trial, an
unconfirmed intent, an absent arm, and rejection of an evaluation paired with
the wrong trial intent.

`make verify-offline-browser`, `make verify-offline`, and `make verify` passed.

## Runtime trace links

The extended `make verify-offline-browser` ran the
[tool-enabled quick start](../offline.md#compare-a-tool-enabled-scenario) with the
production CLI and a disposable governed runtime fixture. The fixture exported
one execution span per arm. Each saved evaluation matched the corresponding
exported trace and span IDs, and the two trace IDs differed.

After the runner exited, Chromium followed both links from the
[trace report quick start](../offline.md#open-both-traces-from-the-comparison-report).
A disposable backend served the exported spans using Jaeger's deep-link route.
The browser verified that each link resolved to the trace, span, and execution
ID for that arm. The cost example displayed **Trace unavailable** for both arms.

A local CLI check covered manual lookup IDs without a configured backend,
HTTPS links with a path prefix and optional span selector, and rejection of
invalid backend URLs. The full disposable offline integration suite passed.
