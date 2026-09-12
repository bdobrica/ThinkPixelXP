# ADR 0001: Versioned experimentation evidence contracts

Status: Accepted

Date: 2026-09-12

## Context

PLAN.md requires contract-first development, immutable treatment identity,
separate assignment and exposure, ITT analysis, and replaceable integrations.
The repository initially had no schemas or accepted ADRs.

## Decision

Publish language-neutral JSON Schema Draft 2020-12 definitions in
`contracts/v1/semantic.schema.json`. The accompanying
[semantic specification](../contracts/semantics.md) defines reference integrity,
publication rules, and lifecycle constraints that structural validation cannot
enforce. Both are normative. The [compatibility policy](../contracts/compatibility.md)
governs revisions.

Use scoped opaque identifiers and positive integer entity versions. Published
manifests, iterations, measurement definitions, and evidence are immutable.
Artifact identity is a SHA-256 digest of exact artifact bytes; resolution is an
adapter responsibility. Configuration affecting execution is itself an immutable
artifact, including provider model bindings and fallback policy.

Operational state and traffic enrollment remain outside immutable iterations.
Assignment algorithms and snapshot schemas are deferred to the deterministic
assignment work; this decision does not choose a hash or implement a runtime.

## Consequences

SDKs and services can share fixtures without sharing implementation types.
Schema validation is necessary but cannot prove artifact availability, reference
integrity, authority, historical immutability, or correct causal analysis. Those
checks belong to publication, ingestion, and analysis implementations as described
in the semantic specification. Strict version dispatch makes accidental field or
enum changes visible. Python's `jsonschema` is a development-only dependency for
testing the actual standard rather than maintaining a partial schema validator.
