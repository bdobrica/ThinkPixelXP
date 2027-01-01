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
