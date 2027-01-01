package contracts

import "regexp"

const ShadowWorkspaceVersion = "1.1.0"
const ShadowWorkspace = "urn:thinkpixel:xp:shadow:" + ShadowWorkspaceVersion + "#/$defs/"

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
