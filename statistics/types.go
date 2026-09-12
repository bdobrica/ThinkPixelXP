// Package statistics implements fixed-horizon, unit-weight analysis over trusted
// ledger generations. An estimate never grants execution or experiment authority.
package statistics

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"thinkpixelxp/ledger"
	xp "thinkpixelxp/sdk/go/assignment"
)

const PlanSchema = "urn:thinkpixel:xp:analysis-plan:1.0.0"
const ResultSchema = "urn:thinkpixel:xp:analysis-result:1.0.0"
const DefaultSRMAlpha = 0.0005
const DefaultMinimum = 100

var ErrInput = errors.New("invalid statistics input or reference")

type Plan struct {
	SchemaVersion     string   `json:"schema_version"`
	Scope             xp.Scope `json:"scope"`
	AnalysisID        string   `json:"analysis_id"`
	ExperimentID      string   `json:"experiment_id"`
	ExperimentVersion int64    `json:"experiment_version"`
	ControlVariant    string   `json:"control_variant"`
	CandidateVariant  string   `json:"candidate_variant"`
	RegisteredAt      string   `json:"registered_at"`
	EnrollmentStart   string   `json:"enrollment_start"`
	EnrollmentEnd     string   `json:"enrollment_end"`
	AnalysisAt        string   `json:"analysis_at"`
	SRMAlpha          float64  `json:"srm_alpha"`
	MinPerVariant     int      `json:"min_per_variant"`
}

// Closure is supplied by a trusted registration/evidence-completeness adapter,
// not inferred from wall-clock time, a trace, or a caller's diagnostic context.
// The adapter attests registration before enrollment and complete evidence through
// the named event-time watermark for this exact plan and projection digest.
type Closure struct {
	PlanDigest       string `json:"plan_digest"`
	ProjectionDigest string `json:"projection_digest"`
	ClosedThrough    string `json:"closed_through"`
}
type ClosureSource interface {
	Closure(context.Context, xp.Scope, string, string) (*Closure, error)
}
type Arm struct {
	VariantID string           `json:"variant_id"`
	Assigned  int              `json:"assigned"`
	Observed  int              `json:"observed"`
	Zero      int              `json:"zero"`
	Missing   int              `json:"missing"`
	Pending   int              `json:"pending"`
	Invalid   int              `json:"invalid"`
	Exposed   int              `json:"exposed"`
	Deviated  int              `json:"deviated"`
	Mean      *ledger.Rational `json:"mean,omitempty"`
}
type SRM struct {
	Method   string     `json:"method"`
	State    string     `json:"state"`
	Alpha    float64    `json:"alpha"`
	Expected [2]float64 `json:"expected"`
	Counts   [2]int     `json:"counts"`
	PValue   *float64   `json:"p_value,omitempty"`
}
type Health struct {
	State         string   `json:"state"`
	DecisionGrade bool     `json:"decision_grade"`
	Reasons       []string `json:"reasons"`
	SRM           SRM      `json:"srm"`
}
type Estimate struct {
	Method     string           `json:"method"`
	State      string           `json:"state"`
	Population string           `json:"population"`
	Difference *ledger.Rational `json:"difference,omitempty"`
	Confidence float64          `json:"confidence"`
	Lower      *float64         `json:"lower,omitempty"`
	Upper      *float64         `json:"upper,omitempty"`
}
type Result struct {
	SchemaVersion      string   `json:"schema_version"`
	Scope              xp.Scope `json:"scope"`
	AnalysisID         string   `json:"analysis_id"`
	PlanDigest         string   `json:"plan_digest"`
	ProjectionDigest   string   `json:"projection_digest"`
	ProjectionRevision uint64   `json:"projection_revision"`
	SourceDigest       string   `json:"source_digest"`
	MetricID           string   `json:"metric_id"`
	MetricVersion      int64    `json:"metric_version"`
	MetricKind         string   `json:"metric_kind"`
	EvaluatedAt        string   `json:"evaluated_at"`
	Arms               [2]Arm   `json:"arms"`
	Health             Health   `json:"health"`
	Estimate           Estimate `json:"estimate"`
}

func wire(v any) []byte { b, _ := json.Marshal(v); return b }

// Digest identifies exact typed JSON inputs, not a cross-language canonical JSON
// standard. External adapters use this helper to bind immutable analysis inputs.
func Digest(v any) string {
	sum := sha256.Sum256(wire(v))
	return "sha256:" + hex.EncodeToString(sum[:])
}
