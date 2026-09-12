package ledger

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"sync"
	"thinkpixelxp/backbone"
	xp "thinkpixelxp/sdk/go/assignment"
	"time"
)

type Engine struct {
	Source     Source
	Registry   Registry
	Artifacts  Artifacts
	Repository Repository
	MaxRecords int
	MaxBytes   int64
	mu         sync.Mutex
}

// Reconcile commits a complete generation or leaves the previous one intact.
// Missing references are retried on every pass, including when raw input is idle.
func (e *Engine) Reconcile(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.Source == nil || e.Repository == nil {
		return ErrStorage
	}
	count, size := e.MaxRecords, e.MaxBytes
	if count == 0 {
		count = 10000
	}
	if size == 0 {
		size = 64 << 20
	}
	records, err := e.Source.Snapshot(ctx, count, size)
	if err != nil {
		return err
	}
	previous, err := e.Repository.Load()
	if err != nil {
		return err
	}
	if previous.SchemaVersion != "" && (previous.SchemaVersion != "1.0.0" || !same(previous.Scope, e.Source.Scope())) {
		return ErrReference
	}
	projection, err := Build(ctx, e.Source.Scope(), records, previous.References, e.Registry, e.Artifacts)
	if err != nil {
		return err
	}
	projection.Revision = previous.Revision
	return e.Repository.Commit(ctx, projection)
}

func Build(ctx context.Context, scope xp.Scope, records []backbone.Record, retained []Reference, registry Registry, artifacts Artifacts) (Projection, error) {
	out := Projection{SchemaVersion: "1.0.0", Scope: scope, Facts: []Fact{}, Units: []Unit{}, References: []Reference{}}
	if !backbone.ValidScope(scope) {
		return out, ErrReference
	}
	c := &catalog{ctx: ctx, scope: scope, registry: registry, artifacts: artifacts, retained: map[string]Reference{}, docs: map[string]document{}}
	for _, r := range retained {
		c.retained[refKey(r.Kind, r.ID, r.Version)] = r
	}
	events := []*event{}
	ids := map[string]string{}
	for _, r := range records {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		parsed, err := backbone.Parse(r.Body)
		if err != nil || r.ReceivedAt.IsZero() {
			return out, ErrReference
		}
		d, err := decode(r.Body)
		if err != nil || !same(d["scope"], scope) {
			return out, ErrReference
		}
		if old, ok := ids[parsed.ID()]; ok {
			if old != parsed.MessageID() {
				return out, ErrReference
			}
			continue
		}
		ids[parsed.ID()] = parsed.MessageID()
		events = append(events, &event{doc: d, payload: obj(d["payload"]), fact: Fact{EventID: parsed.ID(), Kind: str(d["event_type"]), Envelope: append([]byte(nil), r.Body...), ReceivedAt: r.ReceivedAt.UTC().Format(time.RFC3339Nano)}})
	}
	sort.Slice(events, func(i, j int) bool { return events[i].fact.EventID < events[j].fact.EventID })
	assignments := map[string]*event{}
	assignmentEvents := map[string][]*event{}
	for _, ev := range events {
		if ev.fact.Kind == "assignment" {
			ev.correlate(ev)
			err := validateAssignment(c, ev)
			if epoch(str(ev.doc["occurred_at"])) == nil {
				err = reject("event_time_invalid")
			}
			if err = classify(ev, err); err != nil {
				return out, err
			}
			id := str(ev.payload["assignment_id"])
			assignmentEvents[id] = append(assignmentEvents[id], ev)
			if a := assignments[id]; a == nil || a.fact.State != "valid" && ev.fact.State == "valid" {
				assignments[id] = ev
			}
		}
	}
	// A repeated assignment ID is one decision; a conflicting payload is never LWW.
	for id, group := range assignmentEvents {
		a := assignments[id]
		bad := false
		for _, ev := range group {
			if !same(ev.payload, a.payload) || ev.purpose() != a.purpose() {
				bad = true
			}
		}
		if bad {
			for _, ev := range group {
				_ = classify(ev, reject("assignment_identity_conflict"))
			}
		}
	}
	units := map[string][]string{}
	for id, a := range assignments {
		if a.fact.State == "valid" {
			key := string(xp.EncodeFields(a.fact.ExperimentID, strNumber(a.payload["experiment_version"]), str(obj(a.payload["subject"])["unit"]), str(obj(a.payload["subject"])["subject_id"]), a.purpose()))
			units[key] = append(units[key], id)
		}
	}
	for _, group := range units {
		if len(group) > 1 {
			for _, id := range group {
				for _, ev := range assignmentEvents[id] {
					_ = classify(ev, reject("unit_assignment_conflict"))
				}
			}
		}
	}
	for _, ev := range events {
		if ev.fact.Kind != "assignment" {
			err := validateDependent(c, ev, assignments)
			if epoch(str(ev.doc["occurred_at"])) == nil {
				err = reject("event_time_invalid")
			}
			if err = classify(ev, err); err != nil {
				return out, err
			}
		}
	}
	// Conflicting descriptions of the same execution cannot silently join purposes
	// or workflows. Exposures never rewrite the original assigned treatment.
	executions := map[string][]*event{}
	evaluations := map[string][]*event{}
	for _, ev := range events {
		if ev.fact.State == "valid" {
			if id := ev.execution(); id != "" {
				executions[id] = append(executions[id], ev)
			}
			if ev.fact.Kind == "evaluation" {
				id := str(ev.payload["evaluation_id"])
				evaluations[id] = append(evaluations[id], ev)
			}
		}
	}
	for _, group := range executions {
		purposes, workflows := map[string]bool{}, map[string]bool{}
		for _, ev := range group {
			purposes[ev.purpose()] = true
			if ev.workflow() != "" {
				workflows[ev.workflow()] = true
			}
		}
		if len(purposes) > 1 || len(workflows) > 1 {
			for _, ev := range group {
				_ = classify(ev, reject("execution_identity_conflict"))
			}
		}
	}
	for _, group := range evaluations {
		bad := false
		for _, ev := range group {
			if !same(ev.payload, group[0].payload) || ev.doc["occurred_at"] != group[0].doc["occurred_at"] || ev.workflow() != group[0].workflow() {
				bad = true
			}
		}
		if bad {
			for _, ev := range group {
				_ = classify(ev, reject("evaluation_identity_conflict"))
			}
		}
	}
	byAssignment := map[string][]*event{}
	for _, ev := range events {
		out.Facts = append(out.Facts, ev.fact)
		if ev.fact.Kind != "assignment" && ev.fact.AssignmentID != "" {
			byAssignment[ev.fact.AssignmentID] = append(byAssignment[ev.fact.AssignmentID], ev)
		}
	}
	assignmentIDs := make([]string, 0, len(assignments))
	for id := range assignments {
		assignmentIDs = append(assignmentIDs, id)
	}
	sort.Strings(assignmentIDs)
	for _, id := range assignmentIDs {
		a := assignments[id]
		if a.fact.State != "valid" || a.purpose() != "production" {
			continue
		}
		u, err := makeUnit(c, a, byAssignment[id])
		if err != nil {
			return out, err
		}
		out.Units = append(out.Units, u)
	}
	out.References = c.list()
	// Event-ID ordering makes transport order irrelevant to generation provenance.
	digestInput := make([]any, 0, len(events))
	for _, ev := range events {
		digestInput = append(digestInput, []any{ev.fact.EventID, []byte(ev.fact.Envelope), ev.fact.ReceivedAt})
	}
	sum := sha256.Sum256(wire(digestInput))
	out.SourceDigest = "sha256:" + hex.EncodeToString(sum[:])
	return out, ctx.Err()
}

func (e *Engine) Run(ctx context.Context, interval time.Duration, onError func(error)) error {
	if interval <= 0 {
		return ErrReference
	}
	for {
		if err := e.Reconcile(ctx); err != nil && !errors.Is(err, context.Canceled) && onError != nil {
			onError(ErrStorage)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
