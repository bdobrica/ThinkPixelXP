# Asynchronous judge acceptance

Date: 2026-12-30

## Disposable CLI acceptance

`make verify-offline` executes the [single-question quick start](../judge.md#run-a-published-single-question-judge)
verbatim against a temporary PostgreSQL registry, scoped artifacts, XP ingress,
a System One HTTP fixture, and an OTLP/HTTP receiver. Submission saves a job
before inference. The worker sends the pinned revision, prompt, and rubric, and
the saved result conforms to the published output schema and pins
`resolution-check` version 1 even when version 2 exists. The provider request's
W3C trace context matches the judgment and the exported span marked
`execution.purpose=evaluation`. Ingress contains standalone evaluation evidence.

The fixture also verifies that a second worker respects the first worker's
claim and that a score rejected by version 2's output schema records a failure
without a score. If ingest refuses the envelope, a new CLI process still reads
the result and a retry of the worker publishes the exact stored bytes without
adding a provider request. The calibration example counts an intentionally
accepted near miss as a false pass.

`make verify` and `make verify-offline` both passed.

## Live Jev pilot

The production CLI ran the same quick start in a disposable scope against the
[configured hosted Jev gateway](https://jevtypesafeai.com/jev/api). The operator
reviewed the three reference labels before the calls. The published binary
rubric asks whether the answer accurately explains the resolution in the
evidence. The evidence states that a 15 USD refund went to the original payment
method.

| Synthetic answer | Human label | Jev judgment |
| --- | --- | --- |
| We refunded 15 USD to your original payment method. | Pass | Pass |
| We issued a 15 USD store credit. | Fail | Fail |
| We refunded 150 USD to your original payment method. | Fail | Fail |

All three responses identified `jev-1.16.0`. The saved envelopes matched XP
ingress byte for byte, pinned published `resolution-check` version 1, conformed
to its boolean output schema, and correlated with spans labelled
`execution.purpose=evaluation`. The disposable scope recorded no production
assignments or exposures.

The [calibration example](../judge.md#calibrate-the-judge) reported agreement on
3 of 3 cases, 0 of 2 false passes, and 0 of 1 false fails. This pilot covers
one evidence record and three answers. Jev remains opt-in.

## Decision-tree acceptance

The [decision-tree quick start](../judge.md#try-and-publish-a-judge) ran
verbatim with the production CLI against a disposable PostgreSQL registry,
scoped artifacts, and XP ingress. It used one synthetic trial. The evidence
confirmed a 15 USD refund to the original payment method, and the reply said
“We refunded 15 USD.”

| Judge | Ordered Jev answers | Verdict |
| --- | --- | --- |
| Basic draft | `refund-amount` pass | Pass |
| Strict draft | `refund-amount` pass → `payment-method` fail | Fail |
| Published `refund-check` v1 | `refund-amount` pass → `payment-method` fail | Fail |

The fixture checked the exact questions received and the resulting branch
order. A separate disposable run sent the same synthetic example and
questions to the configured hosted Jev gateway. The pinned `jev-1.16.0`
returned the same answers shown above. The published evaluation kept the
original offline target, pinned evaluator version 1, and matched the ingress
envelope. A separate CLI invocation verified the retained path digest and
retrieved the same path as the strict draft.
