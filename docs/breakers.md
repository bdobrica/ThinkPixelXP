# Operational circuit breakers

The opt-in Go `breakers` package enforces all five P0 resource limits, latches a
variant exposure pause, retains audit/outbox state and requires operator resume.
See the [contract](contracts/breakers.md) and [ADR 0009](adr/0009-operational-circuit-breakers.md).
This is a single-owner integration library, not an automatically enabled runtime
service or a statistical stopping mechanism.

## Integration sequence

1. Install an immutable, scoped Policy through a trusted operator/configuration
   path consistent with the published pipeline's guardrail artifact. Cost limits
   use integer millionths of the named currency (1,000,000 means one currency unit).
2. First provision with `breakers.Provision(path, policy, 10000)` using the operator
   provisioning path. On restart use `breakers.Open(path, policy, 10000)`; never
   fall back to Provision on failure. Missing state must not reset the budget. Construct
   `breakers.New(store, policy, authorizer, time.Now)`. Share this owner among **all**
   workers counted by the policy; never create a budget file per request/worker.
3. Implement Authorizer using authenticated request context. Check the production
   assignment and execution ownership against trusted runtime/XP public contracts.
   Distinguish runtime reserve, operator resume and audit-read permissions. Never
   return a trusted actor merely because one appears in a payload.
4. Before exposure and every provider/tool/agent step, call `Reserve` with a stable
   per-effect request ID and conservative resource upper bounds. Enforce provider
   output limits/pricing assumptions and stop on **every** error. Keep this gate
   in addition to ordinary runtime/governance authorization.
5. Construct a scope-bound `NewCancellations(scope)`, register runtime contexts with
   `Cancellations.Register`, and propagate those
   contexts into calls, or supply a remote/process cancellation Aborter. Run `Drain`
   repeatedly with a bounded context and backoff, even when no new events arrive.
6. Inspect `Audit` to diagnose a trip. Once delivery succeeds, an authenticated
   operator calls `Resume` with the current trip event ID. Resume never restores
   an aborted execution, discards reservations or reassigns treatment.

```go
// Within an already authenticated and independently authorized runtime boundary:
err := gate.Reserve(ctx, breakers.Request{
    RequestID: effectID, ExecutionID: executionID, AssignmentID: assignmentID,
    Usage: breakers.Usage{Cost: costUpperBoundMicros, Tokens: inputTokens + outputTokenLimit,
        AgentTurns: 1, ToolCalls: 0},
})
if err != nil {
    // Cancel/withhold this execution; do not retry by inventing a new identity.
    return err
}
// Execute the idempotent effect with enforced bounds and a cancellable context.
```

The context cancellation adapter retains at most 10,000 execution IDs for its
lifetime. It refuses ID reuse and does not kill uncooperative processes. Provider
charges can outlive an RPC; conservative reservation is not invoice reconciliation.
Hourly limits cover admission-time reservations, not arrival-time billing reports.

## JetStream delivery

Use `breakers/natsjs.Publisher{JS: js, Scope: scope}` as the Sink, reusing the
existing `backbone/natsjs.Connect` TLS/external-credential adapter. Operator
credentials provision a separate stream using the existing evidence StreamConfig
with its name replaced by `breakers/natsjs.Stream(scope)` and its subjects replaced
by `[]string{breakers/natsjs.Subject(scope)}`. Keep file storage, Limits retention,
DiscardNew, no expiry, explicit capacity, delete/purge protection, and production
replication. Verify the provisioned settings before routing protected traffic.
Runtime publishing credentials get only this scoped subject/ACK permissions, not
stream-management or operator-resume authority. No stream migration runs implicitly.

The audit itself is durable in the gate store before any publish. Receivers need
durable identity/content deduplication and scoped authorization. A remote consumer
is not the admission authority: every protected exposure still checks the gate.
The initial release does not provide authenticated gate HTTP serving, distributed
reservation coordination, retention/migration, billing reconciliation, remote
runtime termination or automatically wire control-plane/ThinkPixelAR deployments.

## Verification

```sh
go test -race ./breakers/...
make verify PYTHON=.venv/bin/python
make verify-nats
```

The last command uses a disposable local NATS instance for existing semantic
evidence and separate breaker-event delivery. See [verification evidence](evidence/breakers-v1.md).
