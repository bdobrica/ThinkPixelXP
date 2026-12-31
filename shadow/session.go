package shadow

import (
	"encoding/json"
	"regexp"
	"slices"

	cp "thinkpixelxp/controlplane"
)

const (
	sessionSchema          = "urn:thinkpixel:xp:shadow-session:1.0.0#/$defs/"
	maxProjectedInputBytes = 16 << 10
)

var contextValue = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _.-]{0,127}$`)

type sessionTurn struct {
	Version         string `json:"schema_version"`
	SessionID       string `json:"session_id"`
	ShadowRequested bool   `json:"shadow_requested"`
	Turn            turn   `json:"turn"`
}

type sessionReceipt struct {
	SessionID    string          `json:"session_id"`
	Receipt      terminal        `json:"receipt"`
	PriorContext json.RawMessage `json:"prior_context"`
}

func (s sessionConfig) valid() bool {
	if !cp.ValidID(s.ID) || !cp.ValidID(s.ContextFact) || len(s.AllowedValues) == 0 {
		return false
	}
	for _, value := range s.AllowedValues {
		if !contextValue.MatchString(value) {
			return false
		}
	}
	return true
}

// candidateInput projects only the fact that the deployment and control both
// approved. An empty result tells the serving path to skip dispatch.
func (s sessionConfig) candidateInput(input string, raw json.RawMessage) string {
	var context map[string]string
	if !decode(sessionSchema+"PriorContext", raw, &context) || !slices.Contains(s.AllowedValues, context[s.ContextFact]) {
		return ""
	}
	body, _ := json.Marshal(struct {
		Input        string            `json:"input"`
		PriorContext map[string]string `json:"prior_context"`
	}{Input: input, PriorContext: context})
	if len(body) > maxProjectedInputBytes {
		return ""
	}
	return string(body)
}
