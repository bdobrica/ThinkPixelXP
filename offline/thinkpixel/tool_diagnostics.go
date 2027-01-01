package thinkpixel

import (
	"regexp"

	"thinkpixelxp/contracts"
)

var (
	toolEvidenceID      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
	toolEvidenceVersion = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[a-zA-Z0-9.-]+)?$`)
	toolEvidencePolicy  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._/-]{0,127}@[1-9][0-9]{0,15}$`)
)

// ToolDiagnostics binds the immutable tool and guardrail policy in the
// runtime to approved aliases in the operator comparison.
type ToolDiagnostics struct {
	ToolID      string `json:"tool_id"`
	ToolVersion string `json:"tool_version"`
	ToolAlias   string `json:"tool_alias"`
	Policy      string `json:"policy"`
	PolicyAlias string `json:"policy_alias"`
}

type toolDiagnosticsReceipt struct {
	Version string `json:"schema_version"`
	RunID   string `json:"run_id"`
	Tool    *struct {
		ID        string `json:"tool_id"`
		Version   string `json:"tool_version"`
		Outcome   string `json:"outcome"`
		Guardrail *struct {
			EvaluationID string `json:"evaluation_id"`
			Policy       string `json:"policy"`
			Stage        string `json:"stage"`
			Decision     string `json:"decision"`
		} `json:"guardrail"`
	} `json:"tool"`
}

func (p ToolDiagnostics) valid() bool {
	return toolEvidenceID.MatchString(p.ToolID) && len(p.ToolVersion) <= 128 &&
		toolEvidenceVersion.MatchString(p.ToolVersion) && toolEvidencePolicy.MatchString(p.Policy) &&
		diagnosticRoute.MatchString(p.ToolAlias) && diagnosticRoute.MatchString(p.PolicyAlias)
}

func (p ToolDiagnostics) events(receipt *toolDiagnosticsReceipt, used uint64) ([]contracts.ShadowEvent, bool) {
	if receipt == nil || receipt.Version != "1.0.0" || used > 1 || (receipt.Tool != nil) != (used == 1) {
		return nil, false
	}
	events := make([]contracts.ShadowEvent, 0, 2)
	tool := receipt.Tool
	if tool == nil {
		return events, true
	}
	if tool.ID != p.ToolID || tool.Version != p.ToolVersion ||
		(tool.Outcome != "completed" && tool.Outcome != "denied" && tool.Outcome != "failed") {
		return nil, false
	}
	if g := tool.Guardrail; g != nil {
		if g.Policy != p.Policy || g.Stage != "pre_tool" || !toolEvidenceID.MatchString(g.EvaluationID) ||
			!(g.Decision == "allow" && tool.Outcome != "denied" || g.Decision == "block" && tool.Outcome == "denied") {
			return nil, false
		}
		events = append(events, contracts.ShadowEvent{
			Kind: "guardrail", PolicyID: p.PolicyAlias, Stage: g.Stage, Decision: g.Decision,
		})
	} else if tool.Outcome == "completed" {
		return nil, false
	}
	return append(events, contracts.ShadowEvent{Kind: "tool", ToolID: p.ToolAlias, Outcome: tool.Outcome}), true
}
