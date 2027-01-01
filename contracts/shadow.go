package contracts

import "regexp"

const ShadowWorkspaceVersion = "1.1.0"
const ShadowWorkspace = "urn:thinkpixel:xp:shadow:" + ShadowWorkspaceVersion + "#/$defs/"

const ShadowDiagnosticsVersion = "1.2.0"
const ShadowDiagnostics = "urn:thinkpixel:xp:shadow:" + ShadowDiagnosticsVersion + "#/$defs/"

// ShadowTurnDiagnostics contains bounded operational evidence from the runtime.
type ShadowTurnDiagnostics struct {
	Events    []ShadowEvent `json:"events"`
	Truncated bool          `json:"truncated"`
}

// ShadowEvent carries the fields of one schema-validated diagnostic event.
type ShadowEvent struct {
	Kind      string `json:"kind"`
	FromRoute string `json:"from_route,omitempty"`
	ToRoute   string `json:"to_route,omitempty"`
	Reason    string `json:"reason,omitempty"`
	ToolID    string `json:"tool_id,omitempty"`
	Outcome   string `json:"outcome,omitempty"`
	PolicyID  string `json:"policy_id,omitempty"`
	Stage     string `json:"stage,omitempty"`
	Decision  string `json:"decision,omitempty"`
}

var workspaceFile = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func ValidWorkspaceFile(file string) bool { return workspaceFile.MatchString(file) }

// WorkspaceObservation points to the one approved file in a completed
// candidate's isolated runtime Workspace.
type WorkspaceObservation struct {
	SessionID     string `json:"session_id"`
	WorkspaceID   string `json:"workspace_id"`
	File          string `json:"file"`
	InitialDigest string `json:"initial_digest"`
	FinalDigest   string `json:"final_digest"`
}
