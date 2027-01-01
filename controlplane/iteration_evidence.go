package controlplane

import (
	"context"
	"encoding/json"
	"math/big"
	"sort"

	"thinkpixelxp/ledger"
	xp "thinkpixelxp/sdk/go/assignment"
	"thinkpixelxp/sdk/go/telemetry"
	"thinkpixelxp/statistics"
)

type evidenceMetric struct {
	ID      string `json:"metric_id"`
	Version int64  `json:"metric_version"`
}

type guardrailArm struct {
	VariantID string           `json:"variant_id"`
	Observed  int              `json:"observed"`
	Assigned  int              `json:"assigned"`
	Mean      *ledger.Rational `json:"observed_mean,omitempty"`
	sum       big.Rat
}

type guardrailMetric struct {
	evidenceMetric
	Name string         `json:"name"`
	Kind string         `json:"kind,omitempty"`
	Arms []guardrailArm `json:"arms"`
}

type exposureTrace struct {
	EventID     string                     `json:"event_id"`
	VariantID   string                     `json:"variant_id"`
	ExecutionID string                     `json:"execution_id"`
	Trace       telemetry.TraceCorrelation `json:"trace"`
}

type iterationEvidence struct {
	Version    string            `json:"schema_version"`
	Revision   uint64            `json:"projection_revision"`
	Guardrails []guardrailMetric `json:"guardrail_metrics"`
	Exposures  []exposureTrace   `json:"exposure_traces"`
	NextAfter  string            `json:"next_after,omitempty"`
}

func collectIterationEvidence(plan statistics.Plan, projection ledger.Projection, published []byte) iterationEvidence {
	result := iterationEvidence{Version: "1.0.0", Revision: projection.Revision, Guardrails: []guardrailMetric{}, Exposures: []exposureTrace{}}
	var iteration struct {
		Guardrails []evidenceMetric `json:"guardrail_metrics"`
		Variants   []xp.Variant     `json:"variants"`
	}
	// The preview loader validated the published iteration and projection.
	_ = json.Unmarshal(published, &iteration)
	pins := make(map[evidenceMetric]int, len(iteration.Guardrails))
	for _, pin := range iteration.Guardrails {
		pins[pin] = len(result.Guardrails)
		metric := guardrailMetric{evidenceMetric: pin, Name: pin.ID}
		for _, variant := range iteration.Variants {
			metric.Arms = append(metric.Arms, guardrailArm{VariantID: variant.VariantID})
		}
		result.Guardrails = append(result.Guardrails, metric)
	}
	for _, ref := range projection.References {
		index, ok := pins[evidenceMetric{ref.ID, ref.Version}]
		if ref.Kind != "metrics" || !ok {
			continue
		}
		var definition struct {
			evidenceMetric
			Scope xp.Scope `json:"scope"`
			Name  string   `json:"name"`
			Kind  string   `json:"kind"`
		}
		if json.Unmarshal(ref.Body, &definition) == nil && definition.evidenceMetric == result.Guardrails[index].evidenceMetric &&
			definition.Scope == plan.Scope && definition.Name != "" && (definition.Kind == "binary" || definition.Kind == "continuous") {
			result.Guardrails[index].Name, result.Guardrails[index].Kind = definition.Name, definition.Kind
		}
	}
	variants := make(map[string]int, len(iteration.Variants))
	for i, variant := range iteration.Variants {
		variants[variant.VariantID] = i
	}
	type exposureAssignment struct{ id, variant string }
	exposureIDs := map[string]exposureAssignment{}
	for _, unit := range projection.Units {
		arm, ok := variants[unit.VariantID]
		if !ok || unit.ExperimentID != plan.ExperimentID || unit.ExperimentVersion != plan.ExperimentVersion || unit.Weight != 1 {
			continue
		}
		for _, id := range unit.ExposureIDs {
			exposureIDs[id] = exposureAssignment{unit.AssignmentID, unit.VariantID}
		}
		for j := range result.Guardrails {
			result.Guardrails[j].Arms[arm].Assigned++
		}
		for _, measurement := range unit.Measurements {
			index, ok := pins[evidenceMetric{measurement.MetricID, measurement.MetricVersion}]
			if !ok || measurement.State != "observed" {
				continue
			}
			metric := &result.Guardrails[index]
			value := new(big.Rat)
			switch {
			case metric.Kind == "binary" && measurement.Boolean != nil:
				if *measurement.Boolean {
					value.SetInt64(1)
				}
			case metric.Kind == "continuous" && measurement.Number != nil:
				if _, ok := value.SetString(measurement.Number.Numerator + "/" + measurement.Number.Denominator); !ok {
					continue
				}
			default:
				continue
			}
			stats := &metric.Arms[arm]
			stats.Observed++
			stats.sum.Add(&stats.sum, value)
		}
	}
	for i := range result.Guardrails {
		for j := range result.Guardrails[i].Arms {
			arm := &result.Guardrails[i].Arms[j]
			if arm.Observed > 0 {
				mean := new(big.Rat).Quo(&arm.sum, big.NewRat(int64(arm.Observed), 1))
				arm.Mean = &ledger.Rational{Numerator: mean.Num().String(), Denominator: mean.Denom().String()}
			}
		}
	}
	for _, fact := range projection.Facts {
		assignment, ok := exposureIDs[fact.EventID]
		if !ok || fact.AssignmentID != assignment.id || fact.VariantID != assignment.variant ||
			fact.ExperimentID != plan.ExperimentID || fact.ExperimentVersion != plan.ExperimentVersion ||
			fact.Kind != "exposure" || fact.State != "valid" {
			continue
		}
		var envelope struct {
			Scope   xp.Scope                    `json:"scope"`
			EventID string                      `json:"event_id"`
			Purpose string                      `json:"execution_purpose"`
			Trace   *telemetry.TraceCorrelation `json:"trace"`
			Payload struct {
				AssignmentID string `json:"assignment_id"`
				ExecutionID  string `json:"execution_id"`
			} `json:"payload"`
		}
		if json.Unmarshal(fact.Envelope, &envelope) == nil && envelope.Scope == plan.Scope && envelope.EventID == fact.EventID &&
			envelope.Purpose == "production" && envelope.Payload.AssignmentID == assignment.id &&
			ValidID(envelope.Payload.ExecutionID) && envelope.Trace != nil {
			result.Exposures = append(result.Exposures, exposureTrace{fact.EventID, fact.VariantID, envelope.Payload.ExecutionID, *envelope.Trace})
		}
	}
	sort.Slice(result.Exposures, func(i, j int) bool { return result.Exposures[i].EventID < result.Exposures[j].EventID })
	return result
}

func (p *AnalysisPreview) evidencePage(ctx context.Context, service *Service, scope xp.Scope, id string, version int64, after string) ([]byte, error) {
	if after != "" && !ValidID(after) {
		return nil, ErrInvalid
	}
	if err := p.match(ctx, service, scope, id, version); err != nil {
		return nil, err
	}
	page := p.evidence
	start := sort.Search(len(page.Exposures), func(i int) bool { return page.Exposures[i].EventID > after })
	end := min(start+50, len(page.Exposures))
	if end < len(page.Exposures) {
		page.NextAfter = page.Exposures[end-1].EventID
	}
	page.Exposures = page.Exposures[start:end]
	return json.Marshal(page)
}
