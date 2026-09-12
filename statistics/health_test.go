package statistics

import (
	"context"
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"thinkpixelxp/contracts"
	"thinkpixelxp/ledger"
	xp "thinkpixelxp/sdk/go/assignment"
)

type claimSource struct {
	claim *Closure
	err   error
}

func (s claimSource) Closure(context.Context, xp.Scope, string, string) (*Closure, error) {
	return s.claim, s.err
}

func TestClosureBinding(t *testing.T) {
	plan, p := fixture(t, "binary")
	valid := Closure{Digest(plan), Digest(p), plan.AnalysisAt}
	for _, c := range []Closure{
		{"sha256:" + strings.Repeat("0", 64), valid.ProjectionDigest, valid.ClosedThrough},
		{valid.PlanDigest, "sha256:" + strings.Repeat("0", 64), valid.ClosedThrough},
		{valid.PlanDigest, valid.ProjectionDigest, "2026-09-16T00:00:00Z"},
		{valid.PlanDigest, valid.ProjectionDigest, "garbage"},
	} {
		if _, err := Analyze(context.Background(), plan.Scope, plan, p, "2026-09-15T00:00:00Z", claimSource{claim: &c}); err == nil {
			t.Fatal("invalid closure accepted", c)
		}
	}
	valid.ClosedThrough = "2026-09-13T00:00:00Z"
	r := analyze(t, plan, p, claimSource{claim: &valid})
	if r.Health.DecisionGrade || !has(r, "evidence_not_closed") {
		t.Fatal(r)
	}
	if _, err := Analyze(context.Background(), plan.Scope, plan, p, "2026-09-15T00:00:00Z", claimSource{err: ErrInput}); err == nil {
		t.Fatal("closure source failure ignored")
	}
}

func TestSRMInvalidatesEstimate(t *testing.T) {
	plan, p := fixture(t, "binary")
	// Keep every control but only 40 candidate subjects; both exceed the
	// preregistered minimum. SRM still invalidates an available estimate.
	plan.MinPerVariant = 30
	removed := map[string]bool{}
	kept := []ledger.Unit{}
	n := 0
	for _, u := range p.Units {
		if u.VariantID == "B" {
			n++
			if n > 40 {
				removed[u.AssignmentID] = true
				continue
			}
		}
		kept = append(kept, u)
	}
	p.Units = kept
	facts := []ledger.Fact{}
	for _, f := range p.Facts {
		if !removed[f.AssignmentID] {
			facts = append(facts, f)
		}
	}
	p.Facts = facts
	r := analyze(t, plan, p, closed{plan.AnalysisAt})
	if r.Estimate.State != "available" || r.Health.State != "invalid" || r.Health.DecisionGrade || !has(r, "sample_ratio_mismatch") {
		t.Fatal(r)
	}
}

func TestArmOrderAndWithheldAssignments(t *testing.T) {
	plan, p := fixture(t, "binary")
	baseline := analyze(t, plan, p, closed{plan.AnalysisAt})
	reversed := plan
	reversed.ControlVariant, reversed.CandidateVariant = plan.CandidateVariant, plan.ControlVariant
	r := analyze(t, reversed, p, closed{plan.AnalysisAt})
	if rational(r.Estimate.Difference).Cmp(new(big.Rat).Neg(rational(baseline.Estimate.Difference))) != 0 || r.Arms[0].Assigned != baseline.Arms[1].Assigned {
		t.Fatal("control/candidate order ignored")
	}
	for _, state := range []string{"pending", "rejected"} {
		q := clone(p)
		id := q.Units[0].AssignmentID
		q.Units = q.Units[1:]
		for i, f := range q.Facts {
			if f.AssignmentID == id && f.Kind == "assignment" {
				q.Facts[i].State = state
				q.Facts[i].Reason = "test"
			}
		}
		r = analyze(t, plan, q, closed{plan.AnalysisAt})
		if r.Health.DecisionGrade || !has(r, "assignment_"+state) {
			t.Fatal("withheld assignment hidden", r)
		}
		if state == "rejected" && r.Health.State != "invalid" {
			t.Fatal(r)
		}
	}
}

func TestZeroPolicyAndMissingUnit(t *testing.T) {
	plan, p := fixture(t, "binary")
	for i, ref := range p.References {
		if ref.Kind == "metrics" {
			var m map[string]any
			_ = json.Unmarshal(ref.Body, &m)
			m["missing_value_policy"] = "zero"
			p.References[i].Body = wire(m)
		}
	}
	x := false
	p.Units[0].Measurements[0] = ledger.Measurement{MetricID: "metric", MetricVersion: 1, State: "zero", Boolean: &x, EventIDs: []string{}}
	r := analyze(t, plan, p, closed{plan.AnalysisAt})
	if !r.Health.DecisionGrade || r.Arms[0].Zero+r.Arms[1].Zero != 1 || r.Estimate.Population != "itt" {
		t.Fatal(r)
	}
	p.Units = p.Units[1:]
	r = analyze(t, plan, p, closed{plan.AnalysisAt})
	if r.Health.DecisionGrade || !has(r, "unit_missing") || r.Health.SRM.Counts[0]+r.Health.SRM.Counts[1] != 400 {
		t.Fatal(r)
	}
}

func TestNonProductionExclusionAndPendingEvidence(t *testing.T) {
	plan, p := fixture(t, "binary")
	for _, purpose := range []string{"shadow", "replay", "offline", "evaluation"} {
		q := clone(p)
		id := q.Units[0].AssignmentID
		q.Units = q.Units[1:]
		for i, f := range q.Facts {
			if f.AssignmentID != id {
				continue
			}
			var e map[string]any
			_ = json.Unmarshal(f.Envelope, &e)
			e["execution_purpose"] = purpose
			q.Facts[i].Envelope = wire(e)
		}
		r := analyze(t, plan, q, closed{plan.AnalysisAt})
		if r.Arms[0].Assigned+r.Arms[1].Assigned != 399 {
			t.Fatal(purpose, r)
		}
	}
	for _, state := range []string{"pending", "rejected"} {
		q := clone(p)
		for i, f := range q.Facts {
			if f.Kind == "outcome" {
				q.Facts[i].State = state
				q.Facts[i].Reason = "test"
				break
			}
		}
		r := analyze(t, plan, q, closed{plan.AnalysisAt})
		if r.Health.DecisionGrade || !has(r, "evidence_"+state) {
			t.Fatal(r)
		}
	}
}

func TestContractsAndNumericBounds(t *testing.T) {
	plan, p := fixture(t, "continuous")
	var d map[string]any
	_ = json.Unmarshal(wire(plan), &d)
	d["extra"] = true
	if _, err := contracts.Validate(PlanSchema, wire(d)); err == nil {
		t.Fatal("unknown plan field")
	}
	delete(d, "extra")
	d["schema_version"] = "2.0.0"
	if _, err := contracts.Validate(PlanSchema, wire(d)); err == nil {
		t.Fatal("unknown plan release")
	}
	r0 := analyze(t, plan, p, closed{plan.AnalysisAt})
	var result map[string]any
	_ = json.Unmarshal(wire(r0), &result)
	result["schema_version"] = "2.0.0"
	if _, err := contracts.Validate(ResultSchema, wire(result)); err == nil {
		t.Fatal("unknown result release")
	}
	result["schema_version"] = "1.0.0"
	delete(result["estimate"].(map[string]any), "lower")
	if _, err := contracts.Validate(ResultSchema, wire(result)); err == nil {
		t.Fatal("available interval without bounds")
	}
	// A small effect on a huge common baseline survives exact centering.
	baseline := new(big.Int).Exp(big.NewInt(10), big.NewInt(100), nil)
	var a, b moments
	for i := int64(0); i < 100; i++ {
		a.add(new(big.Rat).SetInt(new(big.Int).Add(baseline, big.NewInt(i))))
		b.add(new(big.Rat).SetInt(new(big.Int).Add(baseline, big.NewInt(i+1))))
	}
	e := estimate("continuous", a, b, 30)
	if e.State != "available" || e.Difference.Numerator != "1" {
		t.Fatal(e)
	}
	// If a huge difference swallows the finite radius in float64, do not emit
	// an apparently exact zero-width confidence interval.
	a, b = moments{}, moments{}
	for i := int64(0); i < 100; i++ {
		a.add(big.NewRat(i, 1))
		b.add(new(big.Rat).SetInt(new(big.Int).Add(baseline, big.NewInt(i))))
	}
	if estimate("continuous", a, b, 30).State != "numeric_unavailable" {
		t.Fatal("rounded interval collapsed")
	}
	p.Units[0].Measurements[0].Number = &ledger.Rational{Numerator: "1" + strings.Repeat("0", 1000), Denominator: "1"}
	r := analyze(t, plan, p, closed{plan.AnalysisAt})
	if r.Estimate.State != "numeric_unavailable" || r.Health.DecisionGrade || r.Estimate.Lower != nil {
		t.Fatal(r)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Analyze(ctx, plan.Scope, plan, p, "2026-09-15T00:00:00Z", nil); err == nil {
		t.Fatal("cancellation ignored")
	}
}
