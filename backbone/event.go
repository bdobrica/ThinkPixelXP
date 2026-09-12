// Package backbone implements the versioned XP evidence delivery boundary.
package backbone

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"sort"
	"strconv"
	"strings"
	"thinkpixelxp/contracts"
	xp "thinkpixelxp/sdk/go/assignment"
)

const MaxEventBytes = 256 * 1024

var (
	ErrInvalid     = errors.New("invalid evidence")
	ErrScope       = errors.New("evidence scope or producer mismatch")
	ErrConflict    = errors.New("immutable evidence identity conflict")
	ErrFull        = errors.New("evidence storage capacity reached")
	ErrUnavailable = errors.New("evidence storage or transport unavailable")
)

var kinds = []string{"assignment", "exposure", "outcome", "feedback", "evaluation"}

func ValidScope(scope xp.Scope) bool {
	b, err := json.Marshal(scope)
	if err != nil {
		return false
	}
	_, err = contracts.Validate(contracts.Semantic+"Scope", b)
	return err == nil
}

// Prefix requires a validated scope. Hex encoding preserves opaque ID identity.
func Prefix(scope xp.Scope) string {
	return "xp.v1." + hex.EncodeToString([]byte(scope.OrganizationID)) + "." + hex.EncodeToString([]byte(scope.ProjectID)) + "." + hex.EncodeToString([]byte(scope.EnvironmentID))
}

func Subjects(scope xp.Scope) []string {
	out := make([]string, len(kinds))
	for i, kind := range kinds {
		out[i] = Prefix(scope) + "." + kind
	}
	return out
}

func StreamName(scope xp.Scope) string {
	sum := sha256.Sum256([]byte(Prefix(scope)))
	return "XP_EVIDENCE_" + hex.EncodeToString(sum[:])
}

// Event is validated and immutable to callers. Wire bytes are retained unchanged.
type Event struct {
	body                                                       []byte
	scope                                                      xp.Scope
	id, kind, producer, digest, assignmentID, assignmentDigest string
}

func (e Event) Bytes() []byte     { return append([]byte(nil), e.body...) }
func (e Event) ID() string        { return e.id }
func (e Event) Subject() string   { return Prefix(e.scope) + "." + e.kind }
func (e Event) MessageID() string { return StreamName(e.scope) + ":" + e.id + ":" + e.digest }

// fingerprint compares JSON values, ignoring member order, whitespace and numeric
// spelling, but never rounding through float64. Type/length framing is unambiguous.
func fingerprint(v any) string {
	var encode func(any) []byte
	encode = func(v any) []byte {
		switch x := v.(type) {
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			fields := []string{"object"}
			for _, k := range keys {
				fields = append(fields, k, string(encode(x[k])))
			}
			return xp.EncodeFields(fields...)
		case []any:
			fields := []string{"array"}
			for _, child := range x {
				fields = append(fields, string(encode(child)))
			}
			return xp.EncodeFields(fields...)
		case json.Number:
			n, _ := new(big.Rat).SetString(string(x))
			return xp.EncodeFields("number", n.RatString())
		case string:
			return xp.EncodeFields("string", x)
		case bool:
			if x {
				return []byte("true")
			}
			return []byte("false")
		default:
			return []byte("null")
		}
	}
	sum := sha256.Sum256(encode(v))
	return hex.EncodeToString(sum[:])
}

func Parse(body []byte) (Event, error) {
	if len(body) == 0 || len(body) > MaxEventBytes || !boundedNumbers(body) {
		return Event{}, ErrInvalid
	}
	doc, err := contracts.Validate(contracts.Semantic+"EventEnvelope", body)
	if err != nil {
		return Event{}, ErrInvalid
	}
	scopeDoc := doc["scope"].(map[string]any)
	e := Event{body: append([]byte(nil), body...), scope: xp.Scope{OrganizationID: scopeDoc["organization_id"].(string), ProjectID: scopeDoc["project_id"].(string), EnvironmentID: scopeDoc["environment_id"].(string)}, id: doc["event_id"].(string), kind: doc["event_type"].(string), producer: doc["producer_id"].(string), digest: fingerprint(doc)}
	payload := doc["payload"].(map[string]any)
	if e.kind == "assignment" {
		if timestampKey(payload["assigned_at"].(string)) != timestampKey(doc["occurred_at"].(string)) {
			return Event{}, ErrInvalid
		}
		subject := payload["subject"].(map[string]any)
		if subject["unit"] == "workflow_instance" && subject["subject_id"] != doc["workflow_instance_id"] {
			return Event{}, ErrInvalid
		}
		e.assignmentID = payload["assignment_id"].(string)
		e.assignmentDigest = fingerprint(map[string]any{"payload": payload, "execution_purpose": doc["execution_purpose"]})
	}
	if e.kind == "exposure" {
		seen := map[string]bool{}
		for _, c := range payload["realized_treatment"].(map[string]any)["components"].([]any) {
			id := c.(map[string]any)["component_id"].(string)
			if seen[id] {
				return Event{}, ErrInvalid
			}
			seen[id] = true
		}
	}
	return e, nil
}

// Bound numeric expansion before schema validation and exact rational comparison.
// This is a transport resource limit, not a revision of the semantic JSON schema.
func boundedNumbers(body []byte) bool {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	for {
		token, err := d.Token()
		if err == io.EOF {
			return true
		}
		if err != nil {
			return false
		}
		if n, ok := token.(json.Number); ok {
			if len(n) > 4096 {
				return false
			}
			if i := strings.IndexAny(string(n), "eE"); i >= 0 {
				exponent, err := strconv.ParseInt(string(n)[i+1:], 10, 32)
				if err != nil || exponent < -4096 || exponent > 4096 {
					return false
				}
			}
		}
	}
}

// Both values have already passed the UTC RFC3339 schema. Preserve arbitrary
// fractional precision rather than truncating differing facts to nanoseconds.
func timestampKey(value string) string {
	value = strings.TrimSuffix(strings.ToUpper(value), "Z")
	if strings.Contains(value, ".") {
		value = strings.TrimRight(value, "0")
		value = strings.TrimSuffix(value, ".")
	}
	return value
}
