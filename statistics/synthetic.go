package statistics

import (
	"context"
	"fmt"
	"math"
	"math/rand/v2"
	"time"

	"thinkpixelxp/backbone"
	"thinkpixelxp/ledger"
	xp "thinkpixelxp/sdk/go/assignment"
)

type syntheticRegistry map[string][]byte

func (r syntheticRegistry) Get(_ context.Context, _ xp.Scope, kind, id string, version int64) ([]byte, error) {
	b, ok := r[fmt.Sprintf("%s/%s/%d", kind, id, version)]
	if !ok {
		return nil, ledger.ErrMissing
	}
	return b, nil
}

// GenerateAA creates synthetic evidence only: identical pipelines in both arms,
// actual local SDK assignments and independent null outcomes, reconciled through
// the normal ledger. It never publishes to production registries or event streams.
func GenerateAA(ctx context.Context, seed uint64, n int, unit, kind string) (Plan, ledger.Projection, error) {
	return GenerateAAFixture(ctx, seed, n, unit, kind, false)
}

// GenerateAAFixture optionally adds synthetic exposure traces and one guardrail.
func GenerateAAFixture(ctx context.Context, seed uint64, n int, unit, kind string, diagnostics bool) (Plan, ledger.Projection, error) {
	if n < 1 || n > 10000 || (kind != "binary" && kind != "continuous") {
		return Plan{}, ledger.Projection{}, ErrInput
	}
	scope := xp.Scope{OrganizationID: "aa-synthetic", ProjectID: fmt.Sprintf("seed-%d", seed), EnvironmentID: "qualification"}
	plan := Plan{"1.0.0", scope, "aa-fixed", "aa", 1, "A", "B", "2026-09-11T00:00:00Z", "2026-09-12T00:00:00Z", "2026-09-13T00:00:00Z", "2026-09-14T00:00:00Z", DefaultSRMAlpha, DefaultMinimum}
	artifact := xp.ArtifactReference{Digest: Digest(map[string]any{}), MediaType: "application/json"}
	variants := []xp.Variant{{VariantID: "A", Name: "Control", Pipeline: xp.PipelineReference{PipelineID: "identical", PipelineVersion: 1}, AllocationWeight: 5000}, {VariantID: "B", Name: "Candidate", Pipeline: xp.PipelineReference{PipelineID: "identical", PipelineVersion: 1}, AllocationWeight: 5000}}
	exp := xp.Experiment{ExperimentID: "aa", ExperimentVersion: 1, RandomizationUnit: unit, Eligibility: artifact, Variants: variants, State: "running", TrafficBasisPoints: 10000}
	snapshot := xp.Snapshot{SchemaVersion: "1.0.0", Algorithm: "xp-sha256-v1", Scope: scope, SnapshotID: "snapshot", Revision: 1, Experiments: []xp.Experiment{exp}}
	r := syntheticRegistry{}
	put := func(kind, id string, version int64, doc any) {
		r[fmt.Sprintf("%s/%s/%d", kind, id, version)] = wire(doc)
	}
	guardrails := []metricRef{}
	guardrail := metricRef{"guardrail", 1}
	if diagnostics {
		guardrails = append(guardrails, guardrail)
		put("metrics", guardrail.ID, guardrail.Version, map[string]any{"schema_version": "1.0.0", "scope": scope, "metric_id": guardrail.ID, "metric_version": guardrail.Version, "name": "Synthetic guardrail", "kind": "binary", "analysis_unit": unit, "source": "outcome", "source_key": "guardrail", "aggregation": "any", "direction": "decrease", "window_seconds": 86400, "missing_value_policy": "missing", "published_at": "2026-09-10T00:00:00Z"})
	}
	put("iterations", "aa", 1, map[string]any{"schema_version": "1.0.0", "scope": scope, "experiment_id": "aa", "experiment_version": 1, "randomization_unit": unit, "variants": variants, "eligibility": artifact, "primary_metric": metricRef{"metric", 1}, "guardrail_metrics": guardrails, "published_at": "2026-09-10T00:00:00Z"})
	aggregation := "any"
	if kind == "continuous" {
		aggregation = "mean"
	}
	put("metrics", "metric", 1, map[string]any{"schema_version": "1.0.0", "scope": scope, "metric_id": "metric", "metric_version": 1, "name": "Synthetic outcome", "kind": kind, "analysis_unit": unit, "source": "outcome", "source_key": "metric", "aggregation": aggregation, "direction": "increase", "window_seconds": 86400, "missing_value_policy": "missing", "published_at": "2026-09-10T00:00:00Z"})
	put("pipelines", "identical", 1, map[string]any{"schema_version": "1.0.0", "scope": scope, "pipeline_id": "identical", "pipeline_version": 1, "name": "Identical synthetic pipeline", "components": []any{map[string]any{"component_id": "runtime", "role": "runtime", "artifact": artifact}}, "published_at": "2026-09-10T00:00:00Z"})
	put("snapshots", "snapshot", 0, snapshot)
	index := 0
	client, err := xp.NewClient(scope, func(xp.ArtifactReference, xp.Subject) (bool, error) { return true, nil }, xp.Options{Clock: func() string { return "2026-09-12T12:00:00Z" }, IDFactory: func() string { index++; return fmt.Sprintf("assignment-%d", index) }})
	if err != nil || !client.Refresh(snapshot) {
		return plan, ledger.Projection{}, ErrInput
	}
	rng := rand.New(rand.NewPCG(seed, 0x58505f41415f7631))
	records := []backbone.Record{}
	for i := 0; i < n; i++ {
		if err := ctx.Err(); err != nil {
			return plan, ledger.Projection{}, err
		}
		subject := xp.Subject{Unit: unit, SubjectID: fmt.Sprintf("subject-%d", i)}
		workflow := ""
		if unit == "workflow_instance" {
			workflow = subject.SubjectID
		}
		decision, err := client.Decide("aa", subject, "production", workflow)
		if err != nil || decision.Assignment == nil {
			return plan, ledger.Projection{}, ErrInput
		}
		a := *decision.Assignment
		add := func(id, kind string, payload any, occurred string) {
			envelope := map[string]any{"schema_version": "1.0.0", "scope": scope, "event_id": fmt.Sprintf("%s-%d", id, i), "event_type": kind, "producer_id": "aa-generator", "execution_purpose": "production", "occurred_at": occurred, "payload": payload}
			if diagnostics && kind == "exposure" {
				envelope["trace"] = map[string]string{"trace_id": fmt.Sprintf("%032x", i+1), "span_id": fmt.Sprintf("%016x", i+1)}
			}
			if workflow != "" {
				envelope["workflow_instance_id"] = workflow
			}
			records = append(records, backbone.Record{Body: wire(envelope), ReceivedAt: time.Date(2026, 9, 14, 0, 0, 0, 0, time.UTC)})
		}
		if workflow != "" {
			put("workflows", workflow, 0, map[string]any{"schema_version": "1.0.0", "scope": scope, "workflow_instance_id": workflow, "created_at": "2026-09-12T00:00:00Z", "pinned_assignments": []xp.Assignment{a}})
		}
		add("assignment", "assignment", a, a.AssignedAt)
		if i%4 != 0 {
			add("exposure", "exposure", map[string]any{
				"assignment_id":  a.AssignmentID,
				"execution_id":   fmt.Sprintf("execution-%d", i),
				"exposure_point": "synthetic-outcome",
				"realized_treatment": map[string]any{
					"components":          []any{},
					"protocol_deviations": []any{},
				},
			}, "2026-09-12T12:05:00Z")
		}
		var value any = rng.Float64() < 0.4
		if kind == "continuous" {
			value = math.Round(rng.NormFloat64()*1000) / 1000
		}
		add("outcome", "outcome", map[string]any{"assignment_id": a.AssignmentID, "metric": metricRef{"metric", 1}, "value": value}, "2026-09-12T13:00:00Z")
		if diagnostics && i%4 != 0 {
			add("guardrail", "outcome", map[string]any{"assignment_id": a.AssignmentID, "metric": guardrail, "value": i%5 == 0}, "2026-09-12T13:00:00Z")
		}
	}
	projection, err := ledger.Build(ctx, scope, records, nil, r, nil)
	projection.Revision = 1
	return plan, projection, err
}
