package ledger

import (
	"encoding/json"
	"sort"

	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
)

// TraceAssignments returns one validated assignment fact per assignment ID linked
// by valid evidence in this projection. The caller must establish authorizedScope
// outside telemetry/request fields. Results are diagnostics, not sample counts.
// No trace backend is needed; an absent or sampled-out trace cannot remove units.
func TraceAssignments(p Projection, authorizedScope xp.Scope, traceID string) ([]Fact, error) {
	if p.Scope != authorizedScope {
		return nil, ErrReference
	}
	b, _ := json.Marshal(map[string]string{"trace_id": traceID})
	if _, err := contracts.Validate(contracts.Semantic+"TraceCorrelation", b); err != nil {
		return nil, ErrReference
	}
	linked := map[string]bool{}
	for _, f := range p.Facts {
		if f.State != "valid" || f.AssignmentID == "" {
			continue
		}
		var e struct {
			Trace struct {
				TraceID string `json:"trace_id"`
			} `json:"trace"`
		}
		if json.Unmarshal(f.Envelope, &e) == nil && e.Trace.TraceID == traceID {
			linked[f.AssignmentID] = true
		}
	}
	assignments := map[string]Fact{}
	for _, f := range p.Facts {
		if f.Kind != "assignment" || f.State != "valid" || !linked[f.AssignmentID] {
			continue
		}
		old, found := assignments[f.AssignmentID]
		if !found || f.EventID < old.EventID {
			assignments[f.AssignmentID] = f
		}
	}
	out := make([]Fact, 0, len(assignments))
	for _, f := range assignments {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].AssignmentID < out[j].AssignmentID })
	return out, nil
}
