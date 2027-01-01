# ThinkPixelXP

ThinkPixelXP is an open-source, vendor-neutral experimentation and evaluation plane for AI agents and agentic systems.

It provides immutable treatment identity, deterministic local assignment, assignment/exposure/outcome evidence, OpenTelemetry correlation, offline scenario evaluation, shadow execution, online controlled experiments, experiment health, operational circuit breakers, and statistical analysis.

> **ThinkPixelXP measures treatments. ThinkPixelAG governs them. ThinkPixelAR executes them.**

Experimentation is not runtime authority. XP may select among otherwise valid treatments and evaluate their outcomes, but it does not bypass governance, approvals, resource envelopes, or policy enforcement owned by the rest of the platform.

## Status

ThinkPixelXP is in active implementation. [`PLAN.md`](PLAN.md) defines implementation intent and [`TODO.md`](TODO.md) is the ordered delivery ledger.

The initial ClickHouse analytical layer is available with complete-generation
materialization and scoped diagnostic queries. See the [analytical run guide](docs/analytics.md)
for local setup and `make verify-clickhouse`. Fixed-horizon ITT statistics, SRM health
and synthetic A/A qualification are available; the [statistics guide](docs/statistics.md)
explains preview usage and the trusted closure integration required for decision-grade results.
An opt-in [Go circuit-breaker gate](docs/breakers.md) now adds durable resource caps,
variant exposure pauses, cancellation hooks and audited operator resume.
The [storage guide](docs/storage.md) covers the scoped S3 adapter, opt-in RustFS
development profile and `make verify-storage` compatibility gate.
Immutable [dataset/scenario snapshots](docs/datasets.md) now retain controlled
offline inputs, fixtures, expectations, trial limits and provenance.
The [offline runner](docs/offline.md) compares two published pipelines using a
scenario's trial count and records each evaluation through XP event ingress.

The MVP is intentionally narrow: two immutable pipeline variants, deterministic assignment, explicit exposure, Intent-to-Treat analysis, offline and shadow evaluation, fixed-horizon online A/B analysis, SRM health checks, and resource/cost circuit breakers.

## Quick start

For a local container build, a runnable smoke check, and tagged Quay releases,
see the [container guide](docs/container.md).

Make a local A/B assignment from the repository root with Python 3.10+ and the
example snapshot. The example uses an all-eligible rule for its synthetic inputs.

```sh
PYTHONDONTWRITEBYTECODE=1 PYTHONPATH=sdk/python python3 - <<'PY'
import json
from pathlib import Path
from thinkpixel_xp import DecisionClient

snapshot = json.loads(Path('contracts/assignment/v1/snapshot.example.json').read_text())
client = DecisionClient(snapshot['scope'], eligibility=lambda artifact, subject: True)
if not client.refresh(snapshot):
    raise SystemExit('Snapshot rejected')
decision = client.decide('support-ab', {'unit': 'user', 'subject_id': 'user-001'})
print(decision['status'], decision['assignment']['variant_id'])
PY
```

Expected output is `assigned A`. See the [SDK guide](docs/sdk.md) to integrate
assignment and the [control-plane guide](docs/control-plane.md) to publish snapshots.

To compare two published pipelines on one scenario, follow the
[offline operator quick start](docs/offline.md#quick-start) and
[open the saved comparison](docs/offline.md#open-a-saved-comparison). To try a
judge on a completed trial and inspect its decision path, see the
[judge quick start](docs/judge.md).
Set up a [scoped shadow integration](docs/shadow.md) and
[inspect a candidate beside its control in the browser](docs/shadow.md#quick-start-for-the-browser-comparison),
or [try an isolated candidate workspace write](docs/shadow.md#quick-start-for-one-workspace-write).
Open the [experiment overview](docs/experiments.md#quick-start) to compare a published
iteration’s pipeline pins, assignment and exposure counts, and evidence readiness.
Use the [serving breaker quick start](docs/breakers.md#quick-start-for-one-serving-cost-trip)
to stop an over-budget turn, then [inspect the breaker status](docs/breakers.md#check-circuit-breaker-status-in-the-browser)
on the owner.
Use the [container quick starts](docs/container.md) to run the published image
in Docker Compose or Kubernetes.

## Key concepts

- A **PipelineManifest** identifies the complete treatment being evaluated: runtime, memory/retrieval, model configuration, prompts, tools, policies, and other immutable component references.
- A **Subject** is the experiment randomization unit, for example a request, user, session, or long-running `workflow_instance`.
- An **Assignment** records the treatment selected for a Subject; an **Exposure** records when treatment-specific behavior could actually affect execution.
- The MVP uses **Intent-to-Treat (ITT)** as the primary online analysis rule. Runtime fallback or protocol deviation does not silently move an observation to another variant.
- A **Trace** explains execution. The **experiment ledger** records durable assignment, exposure, outcome, feedback, and evaluation evidence. `trace_id` correlates the two; it is not the experiment event identifier.
- An **Evaluator** is a versioned measurement instrument. Use deterministic checks where the outcome is directly observable. Model-based judges pin the model, prompts, and rubrics. Decision-tree judges also retain the answers and branches that led to a verdict.
- **Offline**, **shadow**, and **online** evaluation share pipeline identity and evidence contracts while retaining different meanings: controlled scenario performance, production-like candidate behavior, and randomized treatment effect.

### Evaluation lifecycle

```mermaid
flowchart LR
    P[Immutable Pipeline A / B]

    P --> OFF[Offline evaluation<br/>controlled scenarios]
    OFF --> SH[Shadow execution<br/>production inputs / no user effect]
    SH --> ON[Online experiment<br/>randomized subjects]

    OFF --> E[Shared traces + XP evidence]
    SH --> E
    ON --> E

    E --> A[Evaluation + statistical analysis]
```

### MVP analysis contract

The first release deliberately keeps the statistical surface small:

- A/B allocation with deterministic assignment;
- binary and continuous metrics;
- explicit analysis units;
- 95% confidence intervals;
- fixed-horizon analysis;
- Sample Ratio Mismatch (SRM) as an experiment-health gate;
- A/A qualification before trusting treatment results.

Operational safety is separate from statistical inference. Per-execution limits for cost, tokens, agent turns, and tool calls, plus variant-level spend limits, can pause new exposure without pretending that the circuit breaker is an experiment conclusion.

## Architecture

```mermaid
flowchart TB
    UI[Experiment API / UI] --> CTRL[Control Service]
    CTRL --> PG[(PostgreSQL)]
    CTRL -->|versioned config snapshots| SDK[Decision SDK / Sidecar]

    SDK --> APP[AI application / agent pipeline]

    APP --> AR[Agent runtime]
    APP --> MEM[Memory / retrieval]
    APP --> GW[Model gateway]
    APP --> TG[Tool gateway]

    AR -. traces + XP events .-> ING[Ingest / OTel Collector]
    MEM -. traces + XP events .-> ING
    GW -. traces + XP events .-> ING
    TG -. traces + XP events .-> ING

    ING --> NATS[NATS JetStream]
    NATS --> CH[(ClickHouse)]
    NATS --> WORK[Workers / materializers / evaluators]
    NATS --> OBJ[S3-compatible object storage]

    OBJ --> RUSTFS[RustFS<br/>development default]

    DATASET[Dataset + scenarios] --> RUNNER[Offline Runner]
    RUNNER --> SANDBOX[Resettable sandbox]
    SANDBOX --> APP2[Candidate pipeline]
    APP2 -. same traces + XP events .-> ING

    SHADOW[Shadow input copy] --> APP2
```

NATS JetStream carries durable experiment evidence with stable `event_id` values and idempotent consumers. Core NATS may be used for ephemeral notifications where durability is not required.

Large datasets, scenario fixtures, evaluation artifacts, and trace payloads use the S3-compatible object-storage interface. RustFS is the development default; production deployments may use another contract-compatible S3 implementation.

## Documentation

- [`PLAN.md`](PLAN.md) — architecture, delivery phases, technology choices, failure semantics, and MVP acceptance criteria.
- [`TODO.md`](TODO.md) — ordered implementation checklist.
- [`docs/adr/`](docs/adr/) — accepted architectural decisions.
- [`docs/contracts/`](docs/contracts/) and [`contracts/`](contracts/) — human-readable and machine-readable experiment and evidence contracts.
- [`ALIGNMENT.md`](ALIGNMENT.md) — component boundaries and integration responsibilities.
- [Control plane](docs/control-plane.md), [event backbone](docs/event-backbone.md), and [telemetry](docs/telemetry.md) — local setup and configuration guides.
- [`docs/evidence/`](docs/evidence/) — implementation and verification evidence, including A/A and assignment-conformance results.

## ThinkPixel platform

This project is part of the **ThinkPixel** family: a modular, vendor-neutral set of components for building governed enterprise AI-agent platforms.

Each component is independently useful. The complete platform is a composition of replaceable services connected through versioned contracts; no component requires the full stack in order to be deployed.

| Component                                                      | Role                                                                                                                                                                                                                                  |
| -------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| [ThinkPixelAG](https://github.com/bdobrica/ThinkPixelAG)       | Agent governance and lifecycle control plane: agent/run authority, policy decisions, resource envelopes, approvals, revocation, and trusted governance state.                                                                         |
| [ThinkPixelAR](https://github.com/bdobrica/ThinkPixelAR)       | Agent runtime: durable Sessions, isolated/disposable execution, harness adaptation, recovery, and runtime events.                                                                                                                     |
| [ThinkPixelWS](https://github.com/bdobrica/ThinkPixelWS)       | Durable roaming Workspaces: persistent work context, immutable generations, materializations, snapshots, forks, and source provenance.                                                                                                |
| [ThinkPixelMEM](https://github.com/bdobrica/ThinkPixelMEM)     | Long-term agent memory: governed learned context, provenance, temporal revisions, retrieval, correction, and forgetting.                                                                                                              |
| [ThinkPixelMP](https://github.com/bdobrica/ThinkPixelMP)       | Marketplace and software supply-chain plane for Skills, runtimes, MCP servers, agent bundles, and other immutable agentic artifacts.                                                                                                  |
| [ThinkPixelTG](https://github.com/bdobrica/ThinkPixelTG)       | Tool gateway and policy-enforcement point for governed tool calls, downstream credentials, side effects, idempotency, and tool evidence.                                                                                              |
| [ThinkPixelLLMGW](https://github.com/bdobrica/ThinkPixelLLMGW) | LLM gateway for provider abstraction, model routing, credentials, budgets, accounting, and model-access policy enforcement.                                                                                                           |
| [ThinkPixelGR](https://github.com/bdobrica/ThinkPixelGR)       | Guardrails evaluator for model, tool, retrieval, and ingestion content. It returns findings/decisions; the calling gateway or service enforces them.                                                                                  |
| [ThinkPixelXP](https://github.com/bdobrica/ThinkPixelXP)       | Experimentation and evaluation plane for immutable pipeline variants: deterministic assignment, exposure/outcome evidence, offline and shadow evaluation, online controlled experiments, experiment health, and statistical analysis. |

### Intended composition

```mermaid
flowchart LR
    C[Clients / IDEs / automation] --> AG[ThinkPixelAG<br/>governance]
    AG -->|governed Run + resource envelope| AR[ThinkPixelAR<br/>runtime]

    MP[ThinkPixelMP<br/>qualified artifacts] -->|immutable resolutions| AG
    MP -.->|runtime / skill / environment refs| AR

    AR <-->|materialize / commit work context| WS[ThinkPixelWS<br/>workspaces]

    AR -->|model calls + governed context| LLMGW[ThinkPixelLLMGW<br/>LLM gateway]
    LLMGW --> MODEL[Model providers]
    LLMGW -.->|pre_model / post_model| GR[ThinkPixelGR<br/>guardrails]

    AR -->|governed tool calls| TG[ThinkPixelTG<br/>tool gateway]
    TG --> SYS[Enterprise systems]
    TG <-->|authorize / approve / meter| AG
    TG -.->|pre_tool / post_tool| GR

    AR <-->|ContextPacks / execution evidence| MEM[ThinkPixelMEM<br/>memory]
    WS -->|source provenance| MEM
    TG -->|verified outcomes| MEM
    MEM <-->|MemoryGrants / memory policy| AG
    MEM -.->|extraction / embeddings / reranking| LLMGW
    MEM -.->|retrieval / ingestion evaluation| GR
    MEM -.->|reviewed procedure candidates| MP

    XP[ThinkPixelXP<br/>experimentation + evaluation]

    MP -.->|immutable treatment / evaluator refs| XP

    XP -.->|experiment config + assignment context| AR
    AR -.->|assignment / exposure / execution evidence| XP

    LLMGW -.->|model / cost / fallback evidence| XP
    TG -.->|tool / side-effect evidence| XP
    MEM -.->|retrieval / memory evidence| XP
    GR -.->|guardrail findings / evaluation signals| XP
    WS -.->|workflow / state provenance| XP
```

ThinkPixelXP is intentionally shown as a **cross-cutting experimentation and evidence plane**, rather than as a mandatory hop in the serving path. Experiment decisions may be evaluated locally by participating components from versioned configuration, while traces, assignments, exposures, outcomes, feedback, and evaluations are collected asynchronously for analysis.

ThinkPixelAG remains authoritative for governance and execution policy: an experiment may select or compare an otherwise valid treatment, but it does not bypass governance, approval, resource-envelope, or policy decisions.

The diagram describes the **target integration model**, not a claim that every edge is implemented in every current release.

### Integration rules

The platform follows a few cross-component rules:

- **Experimentation does not grant authority.** XP may select among treatments that are otherwise valid, but ThinkPixelAG and the relevant enforcement components remain authoritative for policy, approvals, resource envelopes, and revocation.
- **State has one authoritative owner.** XP stores experiment definitions and evidence; it does not read or write another component's database directly.
- **Assignment is local where possible.** Production requests should not depend on a synchronous XP control-plane lookup when deterministic SDK evaluation can use a versioned configuration snapshot.
- **Cross-component identity is explicit.** Experiment, assignment, pipeline, Run/Session/Workspace, workflow, artifact, and trace identities are propagated as versioned context rather than inferred from mutable labels.
- **Integrations are adapters, not domain dependencies.** ThinkPixel-specific integrations remain replaceable with contract-compatible alternatives.
- **Public integration contracts are versioned.** OpenAPI/JSON Schema/protobuf or another explicit wire contract is preferred over importing another repository's internal types.
- **Vendor-specific behavior stays behind adapters.** Model providers, tracing backends, object stores, statistical engines, and execution substrates must not become platform-wide domain contracts.

### Planned integration points

| Integration | Intended contract |
|---|---|
| **MP → XP** | MP supplies immutable artifact/evaluator identities that XP can reference from PipelineManifests and evaluation definitions. Marketplace qualification does not make a treatment authorized to run. |
| **XP → AR** | XP supplies versioned experiment configuration/assignment context. AR executes the selected pipeline only within the authority and resource envelope already granted to the Run. |
| **AR → XP** | AR emits assignment/exposure correlation, workflow identity, execution evidence, and agent-level outcomes without making XP authoritative for runtime state. |
| **WS → XP** | Workspace generations/snapshots may provide scenario or workflow-state provenance for offline/shadow evaluation; WS remains authoritative for Workspace state. |
| **MEM → XP** | MEM emits retrieval/memory component identity, exposure, and evaluation evidence for memory experiments. |
| **TG → XP** | TG contributes trusted tool-call, side-effect, idempotency, latency, and verified-outcome evidence. |
| **LLMGW → XP** | LLMGW contributes realized provider/model identity, token/cost/latency accounting, errors, retries, and fallback evidence. |
| **GR → XP** | GR findings and decisions can be used as experiment outcomes, guardrails, or evaluation signals; a GR result does not itself change experiment authority. |
| **XP ↔ external frameworks** | Third-party runtimes participate through the decision/config contract, XP evidence schema, PipelineManifest references, and OpenTelemetry rather than ThinkPixel-internal types. |

Project-specific implementation status, supported versions, and release qualification belong in each project's own documentation.

## License

Licensed under the terms in [`LICENSE`](LICENSE).
