// Package breakers provides an opt-in, deny-only operational exposure gate.
// An admission is never Run authorization or a statistical conclusion.
package breakers

import (
	"context"
	"encoding/json"
	"errors"
	xp "thinkpixelxp/sdk/go/assignment"
	"time"
)

const Schema = "urn:thinkpixel:xp:breakers:1.0.0#/$defs/"
const MaxCounter int64 = 9007199254740991

var (
	ErrInvalid     = errors.New("invalid breaker input")
	ErrDenied      = errors.New("operational circuit breaker denied execution")
	ErrConflict    = errors.New("breaker identity conflict")
	ErrUnavailable = errors.New("breaker state unavailable")
	ErrFull        = errors.New("breaker retention capacity reached")
)

type Policy struct {
	SchemaVersion          string   `json:"schema_version"`
	Scope                  xp.Scope `json:"scope"`
	PolicyID               string   `json:"policy_id"`
	ExperimentID           string   `json:"experiment_id"`
	ExperimentVersion      int64    `json:"experiment_version"`
	VariantID              string   `json:"variant_id"`
	Currency               string   `json:"currency"`
	MaxCostPerExecution    int64    `json:"max_cost_per_execution"`
	MaxTokensPerExecution  int64    `json:"max_tokens_per_execution"`
	MaxAgentTurns          int64    `json:"max_agent_turns"`
	MaxToolCalls           int64    `json:"max_tool_calls"`
	MaxVariantSpendPerHour int64    `json:"max_variant_spend_per_hour"`
}

// Usage is a conservative reservation made BEFORE a side effect. Cost is in
// integer millionths of the policy currency. There are no refunds in v1.
type Usage struct {
	Cost       int64 `json:"cost"`
	Tokens     int64 `json:"tokens"`
	AgentTurns int64 `json:"agent_turns"`
	ToolCalls  int64 `json:"tool_calls"`
}
type Request struct {
	RequestID    string `json:"request_id"`
	ExecutionID  string `json:"execution_id"`
	AssignmentID string `json:"assignment_id"`
	Usage        Usage  `json:"usage"`
}

// Authorizer is independently trusted. It authenticates the caller, scope and
// request/execution ownership. For reserve it also verifies the original
// production assignment matches this published experiment/version/variant.
// Resume requires an operator role, never a producer credential or model output.
type Authorizer interface {
	Authorize(context.Context, Policy, string, Request) (string, error)
}

type Event struct {
	SchemaVersion     string   `json:"schema_version"`
	Scope             xp.Scope `json:"scope"`
	EventID           string   `json:"event_id"`
	PolicyID          string   `json:"policy_id"`
	ExperimentID      string   `json:"experiment_id"`
	ExperimentVersion int64    `json:"experiment_version"`
	VariantID         string   `json:"variant_id"`
	Action            string   `json:"action"`
	Reason            string   `json:"reason"`
	ActorID           string   `json:"actor_id"`
	ExecutionID       string   `json:"execution_id,omitempty"`
	AssignmentID      string   `json:"assignment_id,omitempty"`
	OccurredAt        string   `json:"occurred_at"`
}

// Sink delivers operational events, NOT semantic v1 EventEnvelopes. It must
// deduplicate stable event IDs. Failure leaves the durable outbox pending.
type Sink interface {
	Publish(context.Context, Event) error
}

// Aborter is a runtime-owned, idempotent cancellation adapter. It must retry
// safely by event ID and must not treat a missing process as a new execution.
type Aborter interface {
	Abort(context.Context, Event) error
}

type execution struct {
	AssignmentID string
	Total        Usage
	Aborted      bool
}
type receipt struct {
	Request Request
	Allowed bool
}
type charge struct {
	At   time.Time
	Cost int64
}
type State struct {
	Policy     Policy
	Executions map[string]execution
	Receipts   map[string]receipt
	Charges    []charge
	Paused     bool
	PauseID    string
	LastTime   time.Time
	Audit      []Event
	Delivered  int
}

// Repository transactions must serialize, be durable and roll back on error.
// One authority owns all reservations for the bound scoped variant. Independent
// files cannot enforce a shared cap. State is operational authority, not a cache.
type Repository interface {
	Update(context.Context, func(*State) error) error
}

// InitialState is for first provisioning by a repository adapter only. Never use
// it to recover missing state: lost operational authority must fail closed.
func InitialState(p Policy) (State, error) {
	if err := validatePolicy(p); err != nil {
		return State{}, err
	}
	return State{Policy: p, Executions: map[string]execution{}, Receipts: map[string]receipt{}, Charges: []charge{}, Audit: []Event{}}, nil
}

func bytes(v any) []byte { b, _ := json.Marshal(v); return b }
