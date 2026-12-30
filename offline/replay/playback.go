// Package replay serves a verified recording through a trial-local tool cursor.
package replay

import (
	"encoding/json"
	"errors"
	"sync"

	"thinkpixelxp/contracts"
	"thinkpixelxp/objectstore"
	xp "thinkpixelxp/sdk/go/assignment"
)

const Schema = "urn:thinkpixel:xp:offline:1.2.0#/$defs/"
const MediaType = "application/vnd.thinkpixel.xp.tool-recording+json"
const MaxBytes = 256 << 10

var ErrDiverged = errors.New("REPLAY_DIVERGED")

// Scenario is the scope and immutable snapshot selection authorized for replay.
type Scenario struct {
	Scope         xp.Scope
	DatasetDigest string
	ID            string
}

type interaction struct {
	tool, version string
	arguments     map[string]any
	response      json.RawMessage
}

// Playback is owned by one trial. The runtime still authorizes each call and
// applies its own budgets before accessing the recording.
type Playback struct {
	mu       sync.Mutex
	steps    []interaction
	next     int
	diverged bool
	closed   bool
}

// Load verifies the exact recording bytes and bounds the interaction count by
// the applicable tool-call ceiling before creating an independent cursor.
func Load(s Scenario, ref xp.ArtifactReference, body []byte, maxCalls int64) (*Playback, error) {
	if len(body) > MaxBytes || ref.MediaType != MediaType || ref.Locator != nil ||
		objectstore.Digest(body) != ref.Digest || !contracts.BoundedNumbers(body) {
		return nil, errors.New("invalid or unavailable tool recording")
	}
	doc, err := contracts.Validate(Schema+"Recording", body)
	if err != nil {
		return nil, errors.New("invalid tool recording")
	}
	identity := doc["scope"].(map[string]any)
	steps := doc["interactions"].([]any)
	if identity["organization_id"] != s.Scope.OrganizationID || identity["project_id"] != s.Scope.ProjectID ||
		identity["environment_id"] != s.Scope.EnvironmentID || doc["dataset_digest"] != s.DatasetDigest ||
		doc["scenario_id"] != s.ID || int64(len(steps)) > maxCalls {
		return nil, errors.New("tool recording does not match the scenario or tool-call ceiling")
	}
	var raw struct {
		Interactions []struct {
			Response json.RawMessage `json:"response"`
		} `json:"interactions"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, errors.New("invalid recorded response")
	}
	playback := &Playback{steps: make([]interaction, 0, len(steps))}
	for i, step := range steps {
		step := step.(map[string]any)
		playback.steps = append(playback.steps, interaction{
			tool: step["tool_id"].(string), version: step["tool_version"].(string),
			arguments: step["arguments"].(map[string]any), response: raw.Interactions[i].Response,
		})
	}
	return playback, nil
}

// InteractionCount returns the number of interactions verified at load time.
func (p *Playback) InteractionCount() int { return len(p.steps) }

// Call consumes the next matching interaction. An uncovered call permanently
// closes coverage and returns no payload. There is no live tool fallback.
func (p *Playback) Call(tool, version string, arguments []byte) (json.RawMessage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.diverged || p.next == len(p.steps) || len(arguments) > MaxBytes || !contracts.BoundedNumbers(arguments) {
		p.diverged = true
		return nil, ErrDiverged
	}
	step := p.steps[p.next]
	actual, err := contracts.Validate(Schema+"Arguments", arguments)
	if err != nil || tool != step.tool || version != step.version || !contracts.EqualValue(step.arguments, actual) {
		p.diverged = true
		return nil, ErrDiverged
	}
	p.next++
	return append(json.RawMessage(nil), step.response...), nil
}

// Complete verifies that a successful runtime execution consumed the entire
// recording. Applications call it after tool dispatch has stopped.
func (p *Playback) Complete() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	if p.diverged || p.next != len(p.steps) {
		p.diverged = true
		return ErrDiverged
	}
	return nil
}
