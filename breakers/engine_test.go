package breakers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	bolt "go.etcd.io/bbolt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"thinkpixelxp/backbone"
	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
	"time"
)

type authority struct{ deny bool }

func (a *authority) Authorize(context.Context, Policy, string, Request) (string, error) {
	if a.deny {
		return "", ErrDenied
	}
	return "operator-or-runtime", nil
}

type sink struct {
	fail   bool
	events []Event
}

func (s *sink) Publish(_ context.Context, e Event) error {
	if s.fail {
		return ErrUnavailable
	}
	if _, err := contracts.Validate(Schema+"Event", bytes(e)); err != nil {
		return err
	}
	s.events = append(s.events, e)
	return nil
}
func policy() Policy {
	return Policy{"1.0.0", xp.Scope{OrganizationID: "synthetic", ProjectID: "breakers", EnvironmentID: "test"}, "limits-v1", "experiment", 1, "A", "USD", 100, 100, 10, 10, 150}
}
func setup(t *testing.T, p Policy) (*Engine, *Store, *time.Time, string, *authority) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gate.db")
	s, err := Provision(path, p, 10000)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	now := time.Date(2026, 9, 12, 12, 0, 0, 0, time.UTC)
	a := &authority{}
	e, err := New(s, p, a, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return e, s, &now, path, a
}
func req(id, exec string, u Usage) Request { return Request{id, exec, "assignment-" + exec, u} }

func TestEveryLimitAndLatchedResume(t *testing.T) {
	for _, tc := range []struct {
		name string
		u    Usage
	}{
		{"max_cost_per_execution", Usage{Cost: 101}}, {"max_tokens_per_execution", Usage{Tokens: 101}}, {"max_agent_turns", Usage{AgentTurns: 11}}, {"max_tool_calls", Usage{ToolCalls: 11}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _, now, _, a := setup(t, policy())
			ctx := context.Background()
			c, _ := NewCancellations(policy().Scope)
			run, err := c.Register(ctx, "run")
			if err != nil {
				t.Fatal(err)
			}
			if err = e.Reserve(ctx, req("trip", "run", tc.u)); !errors.Is(err, ErrDenied) {
				t.Fatal(err)
			}
			audit, err := e.Audit(ctx)
			if err != nil || len(audit) != 2 || audit[0].Reason != tc.name {
				t.Fatal(audit, err)
			}
			*now = now.Add(2 * time.Hour)
			if !errors.Is(e.Reserve(ctx, req("later", "other", Usage{})), ErrDenied) {
				t.Fatal("auto resume")
			}
			if e.Resume(ctx, audit[0].EventID) == nil {
				t.Fatal("resume before abort delivery")
			}
			out := &sink{fail: true}
			if e.Drain(ctx, out, c) == nil {
				t.Fatal("outage swallowed")
			}
			if context.Cause(run) != ErrDenied {
				t.Fatal("run not cancelled")
			}
			out.fail = false
			if err = e.Drain(ctx, out, c); err != nil {
				t.Fatal(err)
			}
			a.deny = true
			if e.Resume(ctx, audit[0].EventID) == nil {
				t.Fatal("operator bypass")
			}
			a.deny = false
			if e.Resume(ctx, "stale") == nil {
				t.Fatal("stale resume")
			}
			if err = e.Resume(ctx, audit[0].EventID); err != nil {
				t.Fatal(err)
			}
			if e.Reserve(ctx, req("old-run", "run", Usage{})) == nil {
				t.Fatal("aborted run revived")
			}
			if err = e.Reserve(ctx, req("new-run", "other", Usage{})); err != nil {
				t.Fatal(err)
			}
			if err = e.Drain(ctx, out, c); err != nil {
				t.Fatal(err)
			}
			if len(out.events) != 3 || out.events[2].Action != "resume" {
				t.Fatal(out.events)
			}
		})
	}
}

func TestConcurrentRollingSpendAndRestart(t *testing.T) {
	p := policy()
	p.MaxVariantSpendPerHour = 10
	e, s, now, path, a := setup(t, p)
	ctx := context.Background()
	var passed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprintf("r-%d", i)
			err := e.Reserve(ctx, req(id, id, Usage{Cost: 1}))
			if err == nil {
				passed.Add(1)
			} else if !errors.Is(err, ErrDenied) {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	if passed.Load() != 10 {
		t.Fatal(passed.Load())
	}
	audit, err := e.Audit(ctx)
	if err != nil || audit[0].Reason != "max_variant_spend_per_hour" {
		t.Fatal(audit, err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path, p, 10000)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	e, err = New(s, p, a, func() time.Time { return *now })
	if err != nil {
		t.Fatal(err)
	}
	if e.Reserve(ctx, req("after-restart", "x", Usage{})) == nil {
		t.Fatal("lost pause")
	}
	c, _ := NewCancellations(p.Scope)
	if err = e.Drain(ctx, &sink{}, c); err != nil {
		t.Fatal(err)
	}
	if err = e.Resume(ctx, audit[0].EventID); err != nil {
		t.Fatal(err)
	}
	// Resume does not reset rolling spend. The exact 60-minute boundary expires.
	*now = now.Add(time.Hour)
	if err = e.Reserve(ctx, req("hour", "fresh", Usage{Cost: 10})); err != nil {
		t.Fatal(err)
	}
	if e.Reserve(ctx, req("overflow", "fresh2", Usage{Cost: 1})) == nil {
		t.Fatal("hourly cap bypass")
	}
}

func TestIdentityClockCapacityAndContracts(t *testing.T) {
	e, s, now, path, a := setup(t, policy())
	ctx := context.Background()
	r := req("one", "run", Usage{Cost: 100, Tokens: 100, AgentTurns: 10, ToolCalls: 10})
	if err := e.Reserve(ctx, r); err != nil {
		t.Fatal(err)
	}
	if err := e.Reserve(ctx, r); err != nil {
		t.Fatal("retry charged", err)
	}
	r.Usage.Cost--
	if !errors.Is(e.Reserve(ctx, r), ErrConflict) {
		t.Fatal("changed receipt")
	}
	a.deny = true
	if e.Reserve(ctx, req("unauthorized", "x", Usage{})) == nil {
		t.Fatal("auth bypass")
	}
	a.deny = false
	*now = now.Add(-time.Second)
	if !errors.Is(e.Reserve(ctx, req("clock", "x", Usage{})), ErrUnavailable) {
		t.Fatal("clock rollback")
	}
	*now = now.Add(time.Second)
	if e.Reserve(ctx, req("negative", "x", Usage{Cost: -1})) == nil {
		t.Fatal("refund bypass")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if e.Reserve(cancelled, req("cancelled", "x", Usage{})) == nil {
		t.Fatal("cancellation ignored")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	p := policy()
	p.Scope.ProjectID = "foreign"
	if other, err := Open(path, p, 10000); err == nil {
		other.Close()
		t.Fatal("scope reuse")
	}
	p = policy()
	p.MaxToolCalls++
	if other, err := Open(path, p, 10000); err == nil {
		other.Close()
		t.Fatal("policy mutation")
	}
	p = policy()
	p.SchemaVersion = "2.0.0"
	if validatePolicy(p) == nil {
		t.Fatal("unknown release")
	}
	small, err := Provision(filepath.Join(t.TempDir(), "small.db"), policy(), 2)
	if err != nil {
		t.Fatal(err)
	}
	defer small.Close()
	limited, _ := New(small, policy(), a, func() time.Time { return *now })
	for _, id := range []string{"a", "b"} {
		if err := limited.Reserve(ctx, req(id, id, Usage{})); err != nil {
			t.Fatal(err)
		}
	}
	if !errors.Is(limited.Reserve(ctx, req("c", "c", Usage{})), ErrFull) {
		t.Fatal("unbounded retention")
	}
}

func TestReservedRetryCannotBypassPause(t *testing.T) {
	e, _, _, _, _ := setup(t, policy())
	ctx := context.Background()
	r := req("first", "run", Usage{Cost: 1})
	if e.Reserve(ctx, r) != nil {
		t.Fatal("admission")
	}
	_ = e.Reserve(ctx, req("trip", "other", Usage{Tokens: 101}))
	if !errors.Is(e.Reserve(ctx, r), ErrDenied) {
		t.Fatal("cached permission bypassed pause")
	}
}

type lostReplySink struct {
	events []Event
	lost   bool
}

func (s *lostReplySink) Publish(_ context.Context, e Event) error {
	s.events = append(s.events, e)
	if !s.lost {
		s.lost = true
		return ErrUnavailable
	}
	return nil
}
func TestLostReplyAndScopeIsolation(t *testing.T) {
	e, s, _, _, _ := setup(t, policy())
	ctx := context.Background()
	c, _ := NewCancellations(policy().Scope)
	run, err := c.Register(ctx, "run")
	if err != nil {
		t.Fatal(err)
	}
	foreign := Event{Scope: policy().Scope, Action: "trip", ExecutionID: "run"}
	foreign.Scope.ProjectID = "other"
	if c.Abort(ctx, foreign) == nil || context.Cause(run) != nil {
		t.Fatal("cross-scope abort")
	}
	if _, err = c.Register(ctx, "run"); err == nil {
		t.Fatal("execution ID reuse")
	}
	if e.Reserve(ctx, req("trip", "run", Usage{Tokens: 101})) == nil {
		t.Fatal("missing trip")
	}
	out := &lostReplySink{}
	if e.Drain(ctx, out, c) == nil {
		t.Fatal("lost reply")
	}
	if err = e.Drain(ctx, out, c); err != nil {
		t.Fatal(err)
	}
	if len(out.events) != 3 || out.events[0] != out.events[1] {
		t.Fatal("unstable event retry")
	}
	p := policy()
	p.Scope.ProjectID = "foreign"
	wrong, _ := New(s, p, &authority{}, time.Now)
	if _, err = wrong.Audit(ctx); err == nil {
		t.Fatal("cross-scope audit")
	}
	if wrong.Drain(ctx, out, c) == nil {
		t.Fatal("cross-scope outbox")
	}
}

func TestResumePreservesBudget(t *testing.T) {
	p := policy()
	p.MaxVariantSpendPerHour = 1
	e, _, _, _, _ := setup(t, p)
	ctx := context.Background()
	if err := e.Reserve(ctx, req("accepted", "a", Usage{Cost: 1})); err != nil {
		t.Fatal(err)
	}
	_ = e.Reserve(ctx, req("trip", "b", Usage{Cost: 1}))
	audit, _ := e.Audit(ctx)
	c, _ := NewCancellations(p.Scope)
	if err := e.Drain(ctx, &sink{}, c); err != nil {
		t.Fatal(err)
	}
	if err := e.Resume(ctx, audit[0].EventID); err != nil {
		t.Fatal(err)
	}
	if e.Reserve(ctx, req("still-spent", "c", Usage{Cost: 1})) == nil {
		t.Fatal("resume reset spend")
	}
}

func TestMissingStateDoesNotResetBudget(t *testing.T) {
	_, s, _, path, _ := setup(t, policy())
	if err := s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket([]byte("breakers-v1")).Delete([]byte("state")) }); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if reopened, err := Open(path, policy(), 10000); err == nil {
		reopened.Close()
		t.Fatal("missing state reset budget")
	}
	if reopened, err := Open(filepath.Join(t.TempDir(), "missing.db"), policy(), 10000); err == nil {
		reopened.Close()
		t.Fatal("missing file silently provisioned")
	}
	if replacement, err := Provision(path, policy(), 10000); err == nil {
		replacement.Close()
		t.Fatal("existing authority replaced")
	}
}

func TestWireIsolationAndClosedSchemas(t *testing.T) {
	var doc map[string]any
	_ = json.Unmarshal(bytes(policy()), &doc)
	doc["extra"] = true
	if _, err := contracts.Validate(Schema+"Policy", bytes(doc)); err == nil {
		t.Fatal("unknown policy property")
	}
	e, _, _, _, _ := setup(t, policy())
	ctx := context.Background()
	_ = e.Reserve(ctx, req("trip", "run", Usage{Tokens: 101}))
	list, err := e.Audit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range list {
		if _, err := contracts.Validate(Schema+"Event", bytes(v)); err != nil {
			t.Fatal(err)
		}
		if _, err := backbone.Parse(bytes(v)); err == nil {
			t.Fatal("operational event entered semantic evidence union")
		}
		v.SchemaVersion = "2.0.0"
		if _, err := contracts.Validate(Schema+"Event", bytes(v)); err == nil {
			t.Fatal("unknown event version")
		}
	}
}
