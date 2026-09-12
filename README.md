# ThinkPixelXP

ThinkPixelXP is an experimentation and evaluation platform for AI systems.

Current implementation: versioned semantic contracts, local deterministic
assignment SDKs in Go (primary), Python, and Node.js, and a Go 1.26.0 PostgreSQL
control plane with audited publication and durable local Go SDK adapters, plus
scoped JetStream evidence transport with retry spooling and an idempotent raw inbox.
The ledger adds reference reconciliation and provisional analysis-unit projections.
The optional Go telemetry adapter adds scoped OTel correlation and safe outbound
HTTP context stripping, with a local Collector; see the [telemetry guide](docs/telemetry.md).
Start with the [control-plane run guide](docs/control-plane.md),
[event backbone run guide](docs/event-backbone.md),
[ledger guide](docs/ledger.md),
[SDK guide](docs/sdk.md), [assignment specification](docs/contracts/assignment.md),
[contract specification](docs/contracts/semantics.md),
[compatibility policy](docs/contracts/compatibility.md), [ADR](docs/adr/0001-semantic-contracts.md),
and [component boundary](ALIGNMENT.md).

To validate contracts and SDKs (Python 3.10+, Go 1.26.0+, Node.js 22+, and Make):

```sh
python3 -m venv .venv
.venv/bin/python -m pip install -r requirements-dev.txt
make verify PYTHON=.venv/bin/python
make verify-postgres # isolated PostgreSQL integration tests; requires Docker
make verify-nats # isolated JetStream integration tests; requires Docker
make verify-ledger # published registry → JetStream → ledger integration; requires Docker
make verify-otel # synthetic OTLP export through a disposable Collector; requires Docker
```

Its purpose is to answer a deceptively simple question with enough evidence to make a production decision:

> Should version B replace version A?

An AI treatment is rarely just a model or prompt. It can include an agent runtime, memory and retrieval, model routing, prompts, tools, guardrails, policies, and application logic. ThinkPixelXP therefore treats the **complete executable pipeline** as the unit being evaluated, while keeping the experiment semantics independent of any particular agent framework or model gateway.

The MVP connects three stages of the same lifecycle:

```text
offline evaluation
        ↓
shadow execution
        ↓
online randomized experiment
```

The same immutable pipeline identity, trace metadata, evaluator provenance, and experiment evidence model are used across all three stages. Their interpretation remains different: offline evaluation measures performance on controlled scenarios, shadow execution measures candidate behavior on production-like inputs without user exposure, and online experimentation estimates the effect of assigning real subjects to a treatment.

---

## Core invariants

ThinkPixelXP is built around a small number of invariants that should survive changes in storage engines, SDK languages, statistical methods, and deployment topology.

### 1. A treatment is reconstructable

An experiment variant resolves to an immutable `PipelineManifest`.

```yaml
pipeline:
  name: support-agent
  version: 18

components:
  runtime:
    artifact: agent-runtime@sha256:...

  memory:
    artifact: memory-service@sha256:...
    configuration:
      strategy: hybrid
      top_k: 8

  model:
    route: support
    model: provider/model-x

  prompt:
    artifact: sha256:...

  tools:
    - artifact: customer-lookup@sha256:...
    - artifact: refund-tool@sha256:...
```

The exact artifact mechanism is implementation-specific. The invariant is that a historical experiment can answer what A and B were supposed to execute.

Published experiment variants are immutable. Changing the treatment produces a new experiment iteration rather than rewriting history.

### 2. Assignment does not depend on a remote request

The control plane publishes versioned experiment configuration to embedded SDKs or sidecars. Eligibility and assignment are evaluated locally from the latest valid snapshot.

A control-plane outage may delay a new experiment or allocation change, but must not make the production application unavailable.

For the MVP, assignments are deterministic and support these randomization scopes:

```text
request
user
session
workflow_instance
```

Long-running agent workflows can pin an assignment to a `workflow_instance`, preventing an active task from silently switching treatments after a later configuration refresh.

### 3. Assignment and exposure are different

Assignment records the result of randomization.

Exposure records the point at which the experimental treatment could actually affect execution.

```text
ASSIGNMENT
user-18271 -> B

EXPOSURE
memory-v2 retrieval started
```

The MVP uses **Intent-to-Treat (ITT)** as its primary online analysis rule: subjects remain analyzed according to the treatment they were randomized to, even if execution later falls back or deviates.

Realized treatment is recorded separately for diagnosis.

```text
assigned_variant = B
realized_model   = X
fallback_reason  = provider_unavailable
```

### 4. Traces and experiment evidence are different systems

Distributed traces explain execution.

The experiment ledger preserves the causal bookkeeping needed for analysis.

The MVP ledger contains:

```text
assignment
exposure
outcome
feedback
evaluation
```

Every event has an immutable `event_id`. A `trace_id` correlates execution; it is not the experiment event identifier and is not normally the randomization key.

### 5. The analysis unit is explicit

A trace can contain many model calls, tool invocations, retrievals, retries, or agent turns. Those are not automatically independent experimental observations.

Every metric defines its intended analysis unit, initially one of:

```text
request
user
session
workflow_instance
```

The analysis pipeline first materializes one record per analysis unit and treatment before applying statistical estimators.

### 6. Evaluators are versioned measurement instruments

Deterministic evaluators should be preferred when the desired outcome is directly observable.

Model-based judges are supported when semantic judgment is required, but every score retains evaluator provenance:

```text
evaluator_id
evaluator_version
judge_model
judge_prompt
rubric
```

The MVP also supports a small human-labelled calibration dataset for checking judge agreement and drift.

---

## MVP lifecycle

### Offline evaluation

A scenario describes the input, controlled environment, expected state, and budgets.

```yaml
scenario:
  id: duplicate-charge-001

input:
  message: >
    I was charged twice for order 9811.

environment:
  fixture: duplicate-charge-customer

expected:
  refund_count: 1
  ticket_status: resolved

limits:
  max_turns: 15
  max_tool_calls: 20
  max_cost: 0.50
```

The runner executes the same scenario against pipeline A and pipeline B, optionally with repeated trials because agent execution is stochastic.

The MVP uses resettable stateful sandboxes. Trace replay is intentionally limited: if a candidate requests an interaction that was not present in the recorded trajectory, the trial becomes:

```text
REPLAY_DIVERGED
```

rather than fabricating a response.

### Shadow execution

A candidate can run asynchronously against a copy of production inputs while its output is not served to the user.

Writes and external side effects must be disabled, redirected, or executed inside an isolated environment.

Shadow mode is useful for measuring:

```text
latency
cost
tool usage
model fallbacks
guardrail failures
judge scores
trajectory differences
```

It is not a replacement for randomized online experimentation because users never experience the candidate treatment.

### Online experimentation

The MVP supports A/B experiments with fixed treatment definitions and deterministic assignment.

Primary online inference uses ITT. Exposure, realized treatment, fallback, and protocol-deviation data remain available for health checks and diagnosis.

The first statistical feature set is deliberately small:

```text
A/B allocation
binary metrics
continuous metrics
95% confidence intervals
sample-ratio-mismatch detection
fixed-horizon analysis
```

Sample Ratio Mismatch (SRM) is a health gate. An experiment with unexplained SRM must not present a treatment winner as decision-grade.

---

## Operational safety

Agent variants can fail economically without failing technically. A looping agent may still return HTTP 200 while multiplying model cost.

The MVP therefore supports hard execution and experiment guardrails:

```text
max cost / execution
max tokens / execution
max agent turns
max tool calls
max variant spend / hour
```

A violated guardrail can terminate an execution and/or pause new exposure to the affected variant.

Circuit breakers are operational controls, not statistical conclusions.

---

## Architecture

```text
                         Experiment API / UI
                                |
                         Control Service
                                |
                           PostgreSQL
                                |
                       config snapshots
                                |
                                v
                           Decision SDK
                                |
                                v
                         AI application
                    /          |           \
                Agent        Memory       Gateway
                    \          |           /
                     \--- traces + events /
                                |
                 OpenTelemetry + XP events
                                |
                         NATS JetStream
                     /          |           \
                    /           |            \
             ClickHouse       Workers      S3 API
                                              |
                                      RustFS in development
```

Offline execution uses the same evidence path:

```text
Dataset + Pipeline A/B
          |
          v
    Offline Runner
          |
    Resettable Sandbox
          |
        Agent
          |
   traces + XP events
          |
      Evaluators
```

### Control-plane state — PostgreSQL

Stores experiment definitions, versions, pipeline manifests, metric metadata, datasets, evaluator definitions, configuration snapshots, identities, and audit state.

### Event backbone — NATS JetStream

ThinkPixelXP uses NATS JetStream for durable experiment/evidence events.

The event model is designed for at-least-once delivery with stable `event_id` values and idempotent consumers.

Logical evidence channels include:

```text
xp.assignment
xp.exposure
xp.outcome
xp.feedback
xp.evaluation
```

Concrete subjects use `xp.v1.<hex-org>.<hex-project>.<hex-environment>.<kind>`;
see the [transport contract](docs/contracts/event-backbone.md). Start local NATS
with `docker compose up -d nats`. Enable ledger reconciliation separately; raw
receipt alone is not analysis approval. Statistical qualification remains pending.

Core NATS may be used for ephemeral notifications where durability is not required, but experiment evidence is published through JetStream.

### Analytical store — ClickHouse

Stores experiment facts, materialized analysis-unit datasets, selected trace metadata, operational metrics, and precomputed experiment results.

### Object storage — S3 API

Large or immutable payloads use an S3-compatible abstraction:

```text
datasets
scenario fixtures
large trace payloads
evaluation artifacts
content-addressed blocks
```

**Development default: RustFS.**

Production remains vendor-neutral and targets the S3 API rather than RustFS-specific behavior. The MVP should only rely on the subset it needs: bucket creation/configuration outside the request path, put/get/head/delete, list/prefix, and presigned access where useful.

### Tracing — OpenTelemetry

ThinkPixelXP adds experiment and pipeline identity to standard traces rather than defining a proprietary tracing protocol.

A minimal attribute set is:

```text
experiment.id
experiment.version
experiment.variant
experiment.assignment_id

pipeline.id
pipeline.version

execution.purpose
```

`execution.purpose` distinguishes at least:

```text
production
shadow
offline
evaluation
replay
```

---

## MVP scope

Included:

```text
immutable PipelineManifest
A/B experiments
local deterministic assignment
request/user/session/workflow randomization
workflow assignment pinning
assignment + exposure events
Intent-to-Treat analysis
outcome + feedback ingestion
OpenTelemetry correlation
SRM
binary + continuous metrics
fixed-horizon confidence intervals
A/A qualification
offline scenarios
resettable sandboxes
deterministic evaluators
versioned LLM judge
human judge calibration dataset
shadow execution
cost/token/turn/tool-call guardrails
variant-level spend circuit breaker
trace drill-down
```

Explicitly deferred:

```text
CUPED
sequential inference
persistent holdouts
experiment layers
cluster-randomized estimators
adaptive allocation / bandits
general state-tree virtualization
automated root-cause clustering
automatic multi-agent causal attribution
full human annotation workflow
general metric DSL
```

The data model should leave room for these features without requiring the MVP to implement them.

---

## MVP acceptance criterion

ThinkPixelXP reaches its first meaningful MVP when it can:

1. define two immutable pipeline variants;
2. evaluate the same variants against a controlled offline scenario dataset;
3. run the candidate in shadow mode against production-like inputs;
4. randomize production subjects locally and deterministically;
5. record assignment, exposure, outcome, feedback, and evaluation evidence;
6. correlate experiment evidence with OpenTelemetry traces;
7. pass A/A and SRM health checks;
8. report a fixed-horizon ITT treatment effect for binary and continuous metrics;
9. enforce execution and variant-level resource guardrails; and
10. drill from an aggregate experiment result into representative traces.

The MVP should answer three questions reliably:

```text
What exactly did we run?

What happened when we ran it?

Did assigning subjects to B improve the outcome we care about?
```

Everything else can grow around those primitives.

---

## Development stack

Initial local/development environment:

```text
PostgreSQL
NATS + JetStream
ClickHouse
RustFS
OpenTelemetry Collector
```

All components should be runnable from one local development environment, with a path to Kubernetes deployments later.

ThinkPixel components can be the first reference integrations:

```text
ThinkPixelAR       agent runtime
ThinkPixelMEM      memory/retrieval
ThinkPixelLLMGW    model gateway
Marketplace        immutable component/evaluator artifacts
```

The ThinkPixelXP APIs and evidence contracts must remain usable by third-party frameworks and services as well.
