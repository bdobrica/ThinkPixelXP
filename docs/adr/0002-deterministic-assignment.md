# ADR 0002: Local deterministic assignment and retained assignment facts

Status: Accepted

Date: 2026-09-12

## Context

ADR 0001 deliberately deferred hashing and operational snapshots. PLAN.md requires
local decisions, independent enrollment and treatment selection, stable manual
ramps, workflow pins, and cross-language conformance. Assignment timestamps and
snapshot provenance cannot be reconstructed by hashing a subject on every request.

## Decision

Adopt `xp-sha256-v1`, specified in the
[assignment contract](../contracts/assignment.md), with UTF-8 length-prefixed
fields, an experiment/iteration/scoped salt, domain-separated SHA-256 hashes,
and unsigned 32-bit integer bucket scaling. Variant order is ASCII ID order.

Publish a separately versioned DecisionSnapshot contract, leaving the original
semantic release unchanged. A snapshot contains locally usable projections of
published iterations and separate operational state and enrollment percentages.
SDKs accept validated, scoped, monotonic snapshots from an authenticated adapter.

Use an atomic assignment-store port to retain the first assignment fact per
iteration/subject and the first workflow pin per experiment. Hashes determine
treatment, not ledger identity. Enrollment reductions affect new subjects only;
pause suppresses decisions without deleting facts or pins. Existing workflows
retain their original iteration across configuration refreshes.

Eligibility is a synchronous local adapter bound to the iteration's immutable
artifact. SDKs exclude non-production purposes from this online decision entry
point. Offline/shadow/evaluation execution remains outside it.

Go is the primary reference SDK for the Go-based ThinkPixel stack; Python and
Node.js provide independent conformance implementations. All use standard
libraries only. An in-memory store is
provided for embedded/testing use; applications supply durable, atomic storage
when facts or workflow pins must survive process loss or span workers. Neither
the store port nor configuration cache supersedes ledger evidence or Run authority.

## Consequences

Assignment adds no network operation to the serving path. Bad refreshes preserve
last-known-good state; a cold SDK without valid configuration returns no assignment.
Outages can delay operational pauses, so runtime authorization remains independent.
Production transport, authenticated refresh, registry publication, and durable
store adapters remain control-plane/integration work. Shared golden vectors and
lifecycle tests exercise all three independently implemented SDKs.
