# ADR 0017: Operator-authored judge trees

Status: Accepted

Date: 2026-12-30

## Decision

Let an operator try a local judge file on a completed offline trial before
publishing it. A draft returns a report to the operator. Published judgments
use the async claim, save and ingress behavior from
[ADR 0016](0016-asynchronous-offline-judgments.md).

Use the same bounded execution logic for drafts and published trees. Each
visited check sends one binary question to the pinned Jev revision. The
operator's file defines the branches and verdicts. XP follows forward branches
and records the visited check IDs, answers and selected destinations. Publish
the exact judge file in the existing model evaluator registry.

## Consequences

Published trees reference a scoped, digest-addressed decision path in the
existing evaluation envelope. The path identifies the exact judge file and
curated input by digest. It contains the answers used to calculate the verdict
and excludes input text, question text and credentials. It supports audit of
the configured decisions and branches. The model's answers remain probabilistic.

The [judge contract](../contracts/judge.md#operator-authored-decision-trees)
defines the opt-in binding, report and storage behavior. Existing binary
evaluator versions remain executable.
