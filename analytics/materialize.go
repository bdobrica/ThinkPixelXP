// Package analytics builds non-authoritative analytical generations from the
// validated ledger. It never acknowledges evidence or makes assignment decisions.
package analytics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"time"

	"thinkpixelxp/contracts"
	"thinkpixelxp/ledger"
	xp "thinkpixelxp/sdk/go/assignment"
)

var ErrInvalid = errors.New("invalid analytical generation")

type Row map[string]any
type Batch struct {
	Scope        xp.Scope
	Revision     uint64
	Generation   string
	SourceDigest string
	Tables       map[string][]Row
}

func TableNames() []string {
	return []string{"raw_events_v1", "facts_v1", "units_v1", "operations_v1", "health_v1", "traces_v1"}
}

func wire(v any) []byte { b, _ := json.Marshal(v); return b }
func hash(v any) string { sum := sha256.Sum256(wire(v)); return hex.EncodeToString(sum[:]) }

// Build accepts only a committed, structurally valid ledger projection. Semantic
// reference validation remains the ledger's job, not ClickHouse SQL inference.
func Build(p ledger.Projection) (Batch, error) {
	b := wire(p)
	if len(b) > 64<<20 {
		return Batch{}, ledger.ErrCapacity
	}
	sum := sha256.Sum256(b)
	out := Batch{Scope: p.Scope, Revision: p.Revision, Generation: hex.EncodeToString(sum[:]), SourceDigest: p.SourceDigest, Tables: map[string][]Row{}}
	if _, err := contracts.Validate("urn:thinkpixel:xp:ledger-projection:1.0.0", b); err != nil {
		return out, ErrInvalid
	}
	for _, name := range TableNames() {
		out.Tables[name] = []Row{}
	}
	add := func(table, id string, row Row) {
		row["organization_id"] = p.Scope.OrganizationID
		row["project_id"] = p.Scope.ProjectID
		row["environment_id"] = p.Scope.EnvironmentID
		row["generation"] = out.Generation
		row["row_id"] = id
		out.Tables[table] = append(out.Tables[table], row)
	}
	counters := map[string]Row{}
	count := func(table, exp string, version int64, variant, purpose, metric string, n int) {
		key := hash([]any{table, exp, version, variant, purpose, metric})
		row := counters[key]
		if row == nil {
			row = Row{"experiment_id": exp, "experiment_version": version, "variant_id": variant, "execution_purpose": purpose, "metric": metric, "value": 0, "table": table}
			counters[key] = row
		}
		row["value"] = row["value"].(int) + n
	}
	ids := map[string]bool{}
	for _, f := range p.Facts {
		if ids[f.EventID] {
			return out, ErrInvalid
		}
		ids[f.EventID] = true
		var e struct {
			Scope      xp.Scope `json:"scope"`
			Purpose    string   `json:"execution_purpose"`
			OccurredAt string   `json:"occurred_at"`
			WorkflowID string   `json:"workflow_instance_id"`
			Payload    struct {
				Status   string `json:"status"`
				Realized struct {
					Deviations []json.RawMessage `json:"protocol_deviations"`
				} `json:"realized_treatment"`
			} `json:"payload"`
			Trace struct {
				TraceID string `json:"trace_id"`
				SpanID  string `json:"span_id"`
			} `json:"trace"`
		}
		if json.Unmarshal(f.Envelope, &e) != nil || e.Scope != p.Scope {
			return out, ErrInvalid
		}
		add("raw_events_v1", f.EventID, Row{"event_id": f.EventID, "event_kind": f.Kind, "occurred_at": e.OccurredAt, "received_at": f.ReceivedAt, "envelope": string(f.Envelope)})
		add("facts_v1", f.EventID, Row{"event_id": f.EventID, "event_kind": f.Kind, "assignment_id": f.AssignmentID, "experiment_id": f.ExperimentID, "experiment_version": f.ExperimentVersion, "variant_id": f.VariantID, "execution_purpose": e.Purpose, "state": f.State, "reason": f.Reason, "fact": string(wire(f))})
		count("operations_v1", f.ExperimentID, f.ExperimentVersion, f.VariantID, e.Purpose, "events."+f.Kind+"."+f.State, 1)
		if f.State == "valid" && f.Kind == "exposure" && len(e.Payload.Realized.Deviations) > 0 {
			count("operations_v1", f.ExperimentID, f.ExperimentVersion, f.VariantID, e.Purpose, "exposures.deviated", 1)
		}
		if f.State == "valid" && f.Kind == "evaluation" {
			count("operations_v1", f.ExperimentID, f.ExperimentVersion, f.VariantID, e.Purpose, "evaluations."+e.Payload.Status, 1)
		}
		if f.State != "valid" {
			count("health_v1", f.ExperimentID, f.ExperimentVersion, f.VariantID, e.Purpose, "facts."+f.State, 1)
		}
		if e.Trace.TraceID != "" {
			add("traces_v1", f.EventID, Row{"event_id": f.EventID, "trace_id": e.Trace.TraceID, "span_id": e.Trace.SpanID, "assignment_id": f.AssignmentID, "execution_purpose": e.Purpose, "workflow_instance_id": e.WorkflowID, "state": f.State, "occurred_at": e.OccurredAt})
		}
	}
	ids = map[string]bool{}
	for _, u := range p.Units {
		id := hash([]any{u.ExperimentID, u.ExperimentVersion, u.Subject})
		if ids[id] || u.Weight != 1 {
			return out, ErrInvalid
		}
		ids[id] = true
		add("units_v1", id, Row{"assignment_id": u.AssignmentID, "experiment_id": u.ExperimentID, "experiment_version": u.ExperimentVersion, "variant_id": u.VariantID, "subject_unit": u.Subject.Unit, "subject_id": u.Subject.SubjectID, "assigned_at": u.AssignedAt, "weight": u.Weight, "unit": string(wire(u))})
		count("health_v1", u.ExperimentID, u.ExperimentVersion, u.VariantID, "production", "units.assigned", 1)
		exposed, deviated := 0, 0
		if len(u.ExposureIDs) > 0 {
			exposed = 1
		}
		if len(u.DeviationIDs) > 0 {
			deviated = 1
		}
		count("health_v1", u.ExperimentID, u.ExperimentVersion, u.VariantID, "production", "units.exposed", exposed)
		count("health_v1", u.ExperimentID, u.ExperimentVersion, u.VariantID, "production", "units.deviated", deviated)
		for _, m := range u.Measurements {
			count("health_v1", u.ExperimentID, u.ExperimentVersion, u.VariantID, "production", "measurements."+m.MetricID+"@"+strconv.FormatInt(m.MetricVersion, 10)+"."+m.State, 1)
		}
	}
	for id, row := range counters {
		table := row["table"].(string)
		delete(row, "table")
		add(table, id, row)
	}
	for _, rows := range out.Tables {
		sort.Slice(rows, func(i, j int) bool { return rows[i]["row_id"].(string) < rows[j]["row_id"].(string) })
	}
	return out, nil
}

type Source interface {
	Load() (ledger.Projection, error)
}
type Sink interface {
	Publish(context.Context, ledger.Projection) error
}

// Run retries the latest durable projection independently of NATS receipt and
// reconciliation. No transient sink failure deletes evidence or stops serving.
func Run(ctx context.Context, source Source, sink Sink, interval time.Duration, report func(error)) error {
	if source == nil || sink == nil || interval <= 0 {
		return ErrInvalid
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		p, err := source.Load()
		if err == nil && p.SchemaVersion != "" {
			err = sink.Publish(ctx, p)
		}
		if err != nil && report != nil {
			report(err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
