# ADR 0016: Asynchronous judgments for standalone offline trials

Status: Accepted

Date: 2026-12-30

## Decision

Use the existing model evaluator publication and evaluation evidence contracts.
A submitter names an exact evaluator version, a completed standalone offline
trial, and a scoped, immutable artifact containing the evidence and answer
selected for judgment. The worker verifies artifact bytes and binds a judgment
to the original trial target. It validates scores against the published output
schema. A rescore receives a new evaluation ID.

Record submission, claim, and the saved result in a scope-bound local queue.
Claim once before dispatch and save before ingress. Retry evidence delivery
using the saved envelope. An interrupted, unconfirmed dispatch requires a
deliberate new submission because the provider may already have processed it.

Use a separate, operator-authorized judge adapter and credential. The first
adapter accepts a pinned Jev revision and one binary rubric. Judge traffic gets
its own evaluation span and standalone evidence. The external boundary strips
internal experiment context. No judge job participates in assignment, exposure,
or the production Run workflow.

## Consequences

The [judge contract](../contracts/judge.md) adds opt-in artifacts and a local
worker while retaining the existing semantic evidence, offline receipts and
deterministic evaluators. It deliberately sends only operator-selected text
to the judge. A calibration result measures agreement on its labelled examples.
Model judgments remain optional measurements.
