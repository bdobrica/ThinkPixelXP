package statistics

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"sort"

	"thinkpixelxp/contracts"
	"thinkpixelxp/ledger"
	xp "thinkpixelxp/sdk/go/assignment"
)

type metricRef struct {
	ID      string `json:"metric_id"`
	Version int64  `json:"metric_version"`
}
type iteration struct {
	Scope    xp.Scope     `json:"scope"`
	ID       string       `json:"experiment_id"`
	Version  int64        `json:"experiment_version"`
	Unit     string       `json:"randomization_unit"`
	Variants []xp.Variant `json:"variants"`
	Primary  metricRef    `json:"primary_metric"`
}
type metric struct {
	Scope   xp.Scope    `json:"scope"`
	ID      string      `json:"metric_id"`
	Version int64       `json:"metric_version"`
	Kind    string      `json:"kind"`
	Unit    string      `json:"analysis_unit"`
	Window  json.Number `json:"window_seconds"`
	Missing string      `json:"missing_value_policy"`
}

func reference(p ledger.Projection, kind, id string, version int64, schema string, out any) error {
	var body []byte
	for _, r := range p.References {
		if r.Kind == kind && r.ID == id && r.Version == version {
			if body != nil && !bytes.Equal(body, r.Body) {
				return ErrInput
			}
			body = r.Body
		}
	}
	if body == nil {
		return ErrInput
	}
	doc, err := contracts.Validate(contracts.Semantic+schema, body)
	if err != nil {
		return fmt.Errorf("%w: retained reference schema", ErrInput)
	}
	if json.Unmarshal(wire(doc), out) != nil {
		return fmt.Errorf("%w: retained reference decoding", ErrInput)
	}
	return nil
}

// Analyze uses one complete trusted projection and the immutable primary metric.
// ClosureSource is an independently trusted integration port; nil allows previews
// only. This function does not register plans, infer completeness, or stop traffic.
func Analyze(ctx context.Context, scope xp.Scope, plan Plan, p ledger.Projection, now string, closure ClosureSource) (Result, error) {
	out := Result{SchemaVersion: "1.0.0", Scope: scope, AnalysisID: plan.AnalysisID, PlanDigest: Digest(plan), ProjectionDigest: Digest(p), ProjectionRevision: p.Revision, SourceDigest: p.SourceDigest, EvaluatedAt: now}
	if scope != p.Scope || scope != plan.Scope || len(wire(p)) > 64<<20 {
		return out, fmt.Errorf("%w: scope or input size", ErrInput)
	}
	if _, err := contracts.Validate(PlanSchema, wire(plan)); err != nil {
		return out, fmt.Errorf("%w: plan schema", ErrInput)
	}
	doc, err := contracts.Validate("urn:thinkpixel:xp:ledger-projection:1.0.0", wire(p))
	// Decode into fresh storage: p is passed by value but its slices/pointers
	// still belong to the caller. Reusing them would mutate digest-bound evidence
	// and retain omitted fields from a previous measurement during normalization.
	var normalized ledger.Projection
	if err != nil {
		return out, fmt.Errorf("%w: projection schema", ErrInput)
	}
	if json.Unmarshal(wire(doc), &normalized) != nil {
		return out, fmt.Errorf("%w: projection decoding", ErrInput)
	}
	p = normalized
	current := timestamp(now)
	start, end, at, registered := timestamp(plan.EnrollmentStart), timestamp(plan.EnrollmentEnd), timestamp(plan.AnalysisAt), timestamp(plan.RegisteredAt)
	if current == nil || len(now) < 20 || now[len(now)-1] != 'Z' || start == nil || end == nil || at == nil || registered == nil || start.Cmp(end) >= 0 || registered.Cmp(start) >= 0 || plan.ControlVariant == plan.CandidateVariant {
		return out, ErrInput
	}
	var iter iteration
	var m metric
	if err := reference(p, "iterations", plan.ExperimentID, plan.ExperimentVersion, "ExperimentVersion", &iter); err != nil {
		return out, err
	}
	if iter.Scope != scope || iter.ID != plan.ExperimentID || iter.Version != plan.ExperimentVersion {
		return out, fmt.Errorf("%w: iteration identity", ErrInput)
	}
	if err := reference(p, "metrics", iter.Primary.ID, iter.Primary.Version, "MetricDefinition", &m); err != nil {
		return out, err
	}
	if m.Scope != scope || m.ID != iter.Primary.ID || m.Version != iter.Primary.Version || m.Unit != iter.Unit {
		return out, fmt.Errorf("%w: metric identity", ErrInput)
	}
	window, ok := new(big.Rat).SetString(string(m.Window))
	if !ok {
		return out, ErrInput
	}
	if at.Cmp(new(big.Rat).Add(end, window)) < 0 {
		return out, ErrInput
	}
	out.MetricID = m.ID
	out.MetricVersion = m.Version
	out.MetricKind = m.Kind
	indexes := map[string]int{plan.ControlVariant: 0, plan.CandidateVariant: 1}
	weights := [2]int64{}
	pipelines := [2]xp.PipelineReference{}
	if len(iter.Variants) != 2 {
		return out, ErrInput
	}
	for _, v := range iter.Variants {
		i, ok := indexes[v.VariantID]
		if !ok || weights[i] != 0 || v.AllocationWeight <= 0 {
			return out, ErrInput
		}
		weights[i] = v.AllocationWeight
		pipelines[i] = v.Pipeline
		out.Arms[i].VariantID = v.VariantID
	}
	if weights[0]+weights[1] != 10000 {
		return out, ErrInput
	}
	reasons := map[string]bool{}
	horizon := current.Cmp(at) >= 0
	closed := false
	if closure != nil {
		claim, err := closure.Closure(ctx, scope, out.PlanDigest, out.ProjectionDigest)
		if err != nil {
			return out, err
		}
		if claim != nil {
			watermark := timestamp(claim.ClosedThrough)
			if claim.PlanDigest != out.PlanDigest || claim.ProjectionDigest != out.ProjectionDigest || watermark == nil || len(claim.ClosedThrough) < 20 || claim.ClosedThrough[len(claim.ClosedThrough)-1] != 'Z' || watermark.Cmp(current) > 0 {
				return out, ErrInput
			}
			closed = watermark.Cmp(at) >= 0
		}
	}
	if !horizon {
		reasons["horizon_open"] = true
	}
	if !closed {
		reasons["evidence_not_closed"] = true
	}
	selected := map[string]xp.Assignment{}
	known := map[string]bool{}
	subjects := map[xp.Subject]string{}
	eventIDs := map[string]bool{}
	for _, f := range p.Facts {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if eventIDs[f.EventID] {
			return out, ErrInput
		}
		eventIDs[f.EventID] = true
		var e struct {
			Purpose string        `json:"execution_purpose"`
			Payload xp.Assignment `json:"payload"`
			Scope   xp.Scope      `json:"scope"`
		}
		if json.Unmarshal(f.Envelope, &e) != nil || e.Scope != scope {
			return out, fmt.Errorf("%w: fact envelope", ErrInput)
		}
		if f.Kind != "assignment" {
			continue
		}
		a := e.Payload
		known[a.AssignmentID] = true
		if e.Purpose != "production" || a.ExperimentID != plan.ExperimentID || a.ExperimentVersion != plan.ExperimentVersion {
			continue
		}
		assigned := timestamp(a.AssignedAt)
		if assigned == nil {
			return out, ErrInput
		}
		if assigned.Cmp(start) < 0 || assigned.Cmp(end) >= 0 {
			continue
		}
		if f.State != "valid" {
			reasons["assignment_"+f.State] = true
			continue
		}
		i, ok := indexes[a.VariantID]
		if !ok || a.Subject.Unit != iter.Unit || a.Pipeline != pipelines[i] {
			return out, ErrInput
		}
		if old, ok := selected[a.AssignmentID]; ok {
			if !bytes.Equal(wire(old), wire(a)) {
				return out, ErrInput
			}
			continue
		}
		if old, ok := subjects[a.Subject]; ok && old != a.AssignmentID {
			return out, ErrInput
		}
		selected[a.AssignmentID] = a
		subjects[a.Subject] = a.AssignmentID
		out.Arms[i].Assigned++
	}
	for _, f := range p.Facts {
		if f.State == "valid" || f.Kind == "assignment" {
			continue
		}
		_, selectedAssignment := selected[f.AssignmentID]
		var e struct {
			Purpose string   `json:"execution_purpose"`
			Scope   xp.Scope `json:"scope"`
		}
		if json.Unmarshal(f.Envelope, &e) != nil || e.Scope != scope {
			return out, ErrInput
		}
		if selectedAssignment || e.Purpose == "production" && !known[f.AssignmentID] && (f.ExperimentID == "" || f.ExperimentID == plan.ExperimentID) {
			reasons["evidence_"+f.State] = true
		}
	}
	seenUnits := map[string]bool{}
	values := [2]moments{}
	for _, u := range p.Units {
		if u.ExperimentID != plan.ExperimentID || u.ExperimentVersion != plan.ExperimentVersion {
			continue
		}
		assigned := timestamp(u.AssignedAt)
		if assigned == nil {
			return out, ErrInput
		}
		if assigned.Cmp(start) < 0 || assigned.Cmp(end) >= 0 {
			continue
		}
		a, ok := selected[u.AssignmentID]
		if !ok || u.Weight != 1 || u.Subject != a.Subject || u.VariantID != a.VariantID || u.AssignedAt != a.AssignedAt || seenUnits[u.AssignmentID] {
			return out, fmt.Errorf("%w: unit assignment identity", ErrInput)
		}
		seenUnits[u.AssignmentID] = true
		i := indexes[u.VariantID]
		arm := &out.Arms[i]
		if len(u.ExposureIDs) > 0 {
			arm.Exposed++
		}
		if len(u.DeviationIDs) > 0 {
			arm.Deviated++
		}
		var measurement *ledger.Measurement
		for j := range u.Measurements {
			v := &u.Measurements[j]
			if v.MetricID == m.ID && v.MetricVersion == m.Version {
				if measurement != nil {
					return out, ErrInput
				}
				measurement = v
			}
		}
		if measurement == nil {
			arm.Pending++
			reasons["measurement_pending"] = true
			continue
		}
		switch measurement.State {
		case "missing":
			arm.Missing++
			reasons["missing_outcomes"] = true
			continue
		case "pending":
			arm.Pending++
			reasons["measurement_pending"] = true
			continue
		case "invalid":
			arm.Invalid++
			reasons["measurement_invalid"] = true
			continue
		case "zero":
			if m.Missing != "zero" || len(measurement.EventIDs) != 0 {
				return out, ErrInput
			}
			arm.Zero++
		case "observed":
			arm.Observed++
		default:
			return out, ErrInput
		}
		var value *big.Rat
		if m.Kind == "binary" {
			if measurement.Boolean == nil || measurement.Number != nil {
				return out, ErrInput
			}
			value = new(big.Rat)
			if *measurement.Boolean {
				value.SetInt64(1)
			}
		} else {
			if measurement.Boolean != nil || measurement.Number == nil {
				return out, ErrInput
			}
			value = rational(measurement.Number)
		}
		if measurement.State == "zero" && (value == nil || value.Sign() != 0) {
			return out, ErrInput
		}
		values[i].add(value)
	}
	for id, a := range selected {
		if !seenUnits[id] {
			out.Arms[indexes[a.VariantID]].Pending++
			reasons["unit_missing"] = true
		}
	}
	out.Health.SRM = srm([2]int{out.Arms[0].Assigned, out.Arms[1].Assigned}, weights, plan.SRMAlpha)
	if out.Health.SRM.State == "fail" {
		reasons["sample_ratio_mismatch"] = true
	}
	if out.Health.SRM.State == "insufficient_data" {
		reasons["srm_insufficient_data"] = true
	}
	for i := range values {
		out.Arms[i].Mean = encoded(values[i].mean())
	}
	out.Estimate = estimate(m.Kind, values[0], values[1], plan.MinPerVariant)
	if out.Estimate.State != "available" {
		reasons[out.Estimate.State] = true
	}
	if out.Arms[0].Missing+out.Arms[1].Missing+out.Arms[0].Pending+out.Arms[1].Pending+out.Arms[0].Invalid+out.Arms[1].Invalid > 0 {
		out.Estimate.Population = "observed_only_diagnostic"
	}
	out.Health.Reasons = []string{}
	for reason := range reasons {
		out.Health.Reasons = append(out.Health.Reasons, reason)
	}
	sort.Strings(out.Health.Reasons)
	out.Health.DecisionGrade = len(reasons) == 0
	out.Health.State = "ready"
	if len(reasons) > 0 {
		out.Health.State = "not_ready"
	}
	if reasons["sample_ratio_mismatch"] || reasons["assignment_rejected"] || reasons["evidence_rejected"] || reasons["measurement_invalid"] {
		out.Health.State = "invalid"
	}
	return out, nil
}
