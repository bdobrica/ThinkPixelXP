package breakers

import (
	"context"
	"crypto/sha256"
	"fmt"
	"sync"
	"thinkpixelxp/contracts"
	"thinkpixelxp/controlplane"
	"time"
)

// Engine must be the single shared owner for a Repository. Construct with New;
// multiple workers share this instance, not separate local budgets.
type Engine struct {
	repo       Repository
	policy     Policy
	auth       Authorizer
	clock      func() time.Time
	deliveryMu sync.Mutex
	ready      chan struct{}
}

func validatePolicy(p Policy) error {
	_, err := contracts.Validate(Schema+"Policy", bytes(p))
	if err != nil {
		return ErrInvalid
	}
	return nil
}
func New(repo Repository, p Policy, auth Authorizer, clock func() time.Time) (*Engine, error) {
	if repo == nil || auth == nil || clock == nil || validatePolicy(p) != nil {
		return nil, ErrInvalid
	}
	return &Engine{repo: repo, policy: p, auth: auth, clock: clock, ready: make(chan struct{}, 1)}, nil
}

// DeliveryReady wakes the single delivery worker after a committed outbox
// change. The worker must also drain on startup and retry failed delivery.
func (e *Engine) DeliveryReady() <-chan struct{} { return e.ready }

func (e *Engine) notifyDelivery() {
	select {
	case e.ready <- struct{}{}:
	default:
	}
}
func (e *Engine) actor(ctx context.Context, action string, r Request) (string, error) {
	a, err := e.auth.Authorize(ctx, e.policy, action, r)
	if err != nil {
		return "", ErrDenied
	}
	if !controlplane.ValidID(a) {
		return "", ErrDenied
	}
	return a, nil
}
func validUsage(u Usage) bool {
	return u.Cost >= 0 && u.Cost <= MaxCounter && u.Tokens >= 0 && u.Tokens <= MaxCounter && u.AgentTurns >= 0 && u.AgentTurns <= MaxCounter && u.ToolCalls >= 0 && u.ToolCalls <= MaxCounter
}
func (e *Engine) transaction(ctx context.Context, fn func(*State) error) error {
	return e.repo.Update(ctx, func(s *State) error {
		if string(bytes(s.Policy)) != string(bytes(e.policy)) {
			return ErrConflict
		}
		if s.Executions == nil || s.Receipts == nil || s.Delivered < 0 || s.Delivered > len(s.Audit) {
			return ErrUnavailable
		}
		return fn(s)
	})
}
func (e *Engine) update(ctx context.Context, fn func(*State, time.Time) error) error {
	return e.transaction(ctx, func(s *State) error {
		now := e.clock().UTC()
		if now.Year() < 1 || now.Year() > 9999 || now.Before(s.LastTime) {
			return ErrUnavailable
		}
		s.LastTime = now
		return fn(s, now)
	})
}
func (e *Engine) event(s *State, at time.Time, action, reason, actor string, r Request) Event {
	// Scope + immutable policy ID + sequence identify every retained event.
	v := Event{SchemaVersion: "1.0.0", Scope: e.policy.Scope, EventID: fmt.Sprintf("%x.%d", sha256.Sum256(bytes(e.policy)), len(s.Audit)+1), PolicyID: e.policy.PolicyID, ExperimentID: e.policy.ExperimentID, ExperimentVersion: e.policy.ExperimentVersion, VariantID: e.policy.VariantID, Action: action, Reason: reason, ActorID: actor, ExecutionID: r.ExecutionID, AssignmentID: r.AssignmentID, OccurredAt: at.Format(time.RFC3339Nano)}
	s.Audit = append(s.Audit, v)
	return v
}

// Reserve must precede every protected boundary, including exposure (zero usage
// is allowed). Reuse request IDs only for delivery retry, never another effect.
// An identical retry does not charge twice, but a subsequent pause/abort denies it.
func (e *Engine) Reserve(ctx context.Context, r Request) error {
	if !controlplane.ValidID(r.RequestID) || !controlplane.ValidID(r.ExecutionID) || !controlplane.ValidID(r.AssignmentID) || !validUsage(r.Usage) {
		return ErrInvalid
	}
	actor, err := e.actor(ctx, "reserve", r)
	if err != nil {
		return err
	}
	allowed, tripped := false, false
	err = e.update(ctx, func(s *State, now time.Time) error {
		x, exists := s.Executions[r.ExecutionID]
		if exists && x.AssignmentID != r.AssignmentID {
			return ErrConflict
		}
		if old, ok := s.Receipts[r.RequestID]; ok {
			if old.Request != r {
				return ErrConflict
			}
			allowed = old.Allowed && !s.Paused && !x.Aborted
			return nil
		}
		if s.Paused || x.Aborted {
			return nil
		}
		x.AssignmentID = r.AssignmentID
		active := []charge{}
		spent := int64(0)
		for _, c := range s.Charges {
			if c.At.After(now.Add(-time.Hour)) {
				active = append(active, c)
				if c.Cost < 0 || c.Cost > MaxCounter-spent {
					return ErrUnavailable
				}
				spent += c.Cost
			}
		}
		s.Charges = active
		reason := ""
		checks := []struct {
			used, delta, limit int64
			reason             string
		}{
			{x.Total.Cost, r.Usage.Cost, e.policy.MaxCostPerExecution, "max_cost_per_execution"},
			{x.Total.Tokens, r.Usage.Tokens, e.policy.MaxTokensPerExecution, "max_tokens_per_execution"},
			{x.Total.AgentTurns, r.Usage.AgentTurns, e.policy.MaxAgentTurns, "max_agent_turns"},
			{x.Total.ToolCalls, r.Usage.ToolCalls, e.policy.MaxToolCalls, "max_tool_calls"},
			{spent, r.Usage.Cost, e.policy.MaxVariantSpendPerHour, "max_variant_spend_per_hour"},
		}
		for _, c := range checks {
			if c.used < 0 || c.used > c.limit || c.delta > c.limit-c.used {
				reason = c.reason
				break
			}
		}
		if reason != "" {
			tripped = true
			x.Aborted = true
			s.Paused = true
			trip := e.event(s, now, "trip", reason, actor, r)
			s.PauseID = trip.EventID
			e.event(s, now, "pause", reason, actor, Request{})
		} else {
			x.Total.Cost += r.Usage.Cost
			x.Total.Tokens += r.Usage.Tokens
			x.Total.AgentTurns += r.Usage.AgentTurns
			x.Total.ToolCalls += r.Usage.ToolCalls
			if r.Usage.Cost > 0 {
				s.Charges = append(s.Charges, charge{now, r.Usage.Cost})
			}
			allowed = true
		}
		s.Executions[r.ExecutionID] = x
		s.Receipts[r.RequestID] = receipt{r, allowed}
		return nil
	})
	if err != nil {
		return err
	}
	if tripped {
		e.notifyDelivery()
	}
	if !allowed {
		return ErrDenied
	}
	return nil
}

// Resume requires the exact current trip ID, a trusted operator and delivered
// trip/pause events. It never clears spent budget or an aborted execution.
func (e *Engine) Resume(ctx context.Context, expectedTrip string) error {
	actor, err := e.actor(ctx, "resume", Request{})
	if err != nil {
		return err
	}
	e.deliveryMu.Lock()
	defer e.deliveryMu.Unlock()
	err = e.update(ctx, func(s *State, now time.Time) error {
		if !s.Paused || s.PauseID != expectedTrip || s.Delivered != len(s.Audit) {
			return ErrConflict
		}
		s.Paused = false
		e.event(s, now, "resume", "operator_resume", actor, Request{})
		return nil
	})
	if err == nil {
		e.notifyDelivery()
	}
	return err
}

// Drain retries in order. Abort happens before trip publication. A lost response
// repeats the SAME event, so adapters must be idempotent. Local pause is already
// durable and does not depend on transport or abort availability.
func (e *Engine) Drain(ctx context.Context, sink Sink, abort Aborter) error {
	if sink == nil || abort == nil {
		return ErrInvalid
	}
	e.deliveryMu.Lock()
	defer e.deliveryMu.Unlock()
	for {
		var v Event
		done := false
		err := e.transaction(ctx, func(s *State) error {
			if s.Delivered == len(s.Audit) {
				done = true
				return nil
			}
			v = s.Audit[s.Delivered]
			return nil
		})
		if err != nil || done {
			return err
		}
		if v.Action == "trip" {
			if err = abort.Abort(ctx, v); err != nil {
				return err
			}
		}
		if err = sink.Publish(ctx, v); err != nil {
			return err
		}
		if err = e.transaction(ctx, func(s *State) error {
			if s.Delivered >= len(s.Audit) || s.Audit[s.Delivered].EventID != v.EventID {
				return ErrConflict
			}
			s.Delivered++
			return nil
		}); err != nil {
			return err
		}
	}
}
func (e *Engine) Audit(ctx context.Context) ([]Event, error) {
	if _, err := e.actor(ctx, "audit", Request{}); err != nil {
		return nil, err
	}
	var result []Event
	err := e.transaction(ctx, func(s *State) error { result = append([]Event{}, s.Audit...); return nil })
	return result, err
}

// Status reads the durable latch and its associated trip from the same transaction.
// The last trip remains available after resume. Access requires audit authority.
func (e *Engine) Status(ctx context.Context) (paused bool, latestTrip *Event, err error) {
	if _, err := e.actor(ctx, "audit", Request{}); err != nil {
		return false, nil, err
	}
	err = e.transaction(ctx, func(s *State) error {
		paused = s.Paused
		if !s.Paused && s.PauseID == "" && len(s.Audit) == 0 {
			return nil
		}
		for i := len(s.Audit) - 1; i >= 0; i-- {
			trip := s.Audit[i]
			if trip.Action == "trip" && trip.EventID == s.PauseID {
				latestTrip = &trip
				return nil
			}
		}
		return ErrUnavailable
	})
	return paused, latestTrip, err
}
